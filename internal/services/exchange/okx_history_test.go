package exchange

import (
	"errors"
	"sort"
	"strconv"
	"testing"
	"time"
)

// fakeOKXHistory імітує /api/v5/account/positions-history: записи відсортовані
// від найновіших, after = "повернути записи з uTime < after", ліміт 100.
type fakeOKXHistory struct {
	items  []okxPosHistItem // від найновіших до найстаріших
	calls  []string         // значення after у кожному запиті
	failAt int              // номер запиту (з 1), що повертає помилку; 0 = ніколи
}

func (f *fakeOKXHistory) fetch(after string) (string, []okxPosHistItem, error) {
	f.calls = append(f.calls, after)
	if f.failAt > 0 && len(f.calls) == f.failAt {
		return "", nil, errors.New("network timeout")
	}
	var page []okxPosHistItem
	for _, it := range f.items {
		if after != "" {
			a, _ := strconv.ParseInt(after, 10, 64)
			if parseInt64(it.UTime) >= a {
				continue
			}
		}
		page = append(page, it)
		if len(page) == okxHistoryPageLimit {
			break
		}
	}
	return "0", page, nil
}

// genHistory: n позицій, uTime від newestMs униз з кроком stepMs.
func genHistory(n int, newestMs, stepMs int64) []okxPosHistItem {
	out := make([]okxPosHistItem, n)
	for i := 0; i < n; i++ {
		out[i] = okxPosHistItem{
			PosId: strconv.Itoa(1000 + i),
			UTime: strconv.FormatInt(newestMs-int64(i)*stepMs, 10),
		}
	}
	return out
}

func TestPaginatePositionsHistory_MoreThanOnePage(t *testing.T) {
	// 250 позицій — раніше повертались лише перші 100
	f := &fakeOKXHistory{items: genHistory(250, 1_800_000_000_000, 60_000)}
	got, err := paginatePositionsHistory(f.fetch, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 250 {
		t.Fatalf("got %d positions, want 250 (pages requested: %v)", len(got), f.calls)
	}
	if len(f.calls) != 3 || f.calls[0] != "" {
		t.Errorf("calls = %v, want 3 pages starting without cursor", f.calls)
	}
	seen := map[string]bool{}
	for _, it := range got {
		if seen[it.PosId] {
			t.Fatalf("duplicate posId %s", it.PosId)
		}
		seen[it.PosId] = true
	}
}

func TestPaginatePositionsHistory_StopsAtSyncWindow(t *testing.T) {
	newest := int64(1_800_000_000_000)
	f := &fakeOKXHistory{items: genHistory(1000, newest, 60_000)}
	// вікно: останні 150 хвилин → потрібні ~150 записів, а не всі 1000
	startMs := newest - 150*60_000
	got, err := paginatePositionsHistory(f.fetch, startMs, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 2 {
		t.Errorf("pages = %d, want 2 (stop once older than startMs)", len(f.calls))
	}
	inWindow := 0
	for _, it := range got {
		if parseInt64(it.UTime) >= startMs {
			inWindow++
		}
	}
	if inWindow != 151 {
		t.Errorf("positions inside window = %d, want 151", inWindow)
	}
}

func TestPaginatePositionsHistory_SameUTimeOnPageBoundary(t *testing.T) {
	// 100-й і 101-й записи мають однаковий uTime — не можна загубити 101-й
	items := genHistory(150, 1_800_000_000_000, 1_000)
	items[100].UTime = items[99].UTime
	f := &fakeOKXHistory{items: items}
	got, err := paginatePositionsHistory(f.fetch, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 150 {
		t.Fatalf("got %d, want 150", len(got))
	}
	ids := make([]string, 0, len(got))
	for _, it := range got {
		ids = append(ids, it.PosId)
	}
	sort.Strings(ids)
	for i := 1; i < len(ids); i++ {
		if ids[i] == ids[i-1] {
			t.Fatalf("duplicate posId %s after boundary re-fetch", ids[i])
		}
	}
}

func TestPaginatePositionsHistory_Errors(t *testing.T) {
	// помилка першої сторінки — повертається
	f := &fakeOKXHistory{items: genHistory(10, 1_800_000_000_000, 1_000), failAt: 1}
	if _, err := paginatePositionsHistory(f.fetch, 0, 0); err == nil {
		t.Error("expected error from the first page")
	}
	// помилка другої сторінки — повертаємо вже отримані 100
	f = &fakeOKXHistory{items: genHistory(250, 1_800_000_000_000, 1_000), failAt: 2}
	got, err := paginatePositionsHistory(f.fetch, 0, 0)
	if err != nil || len(got) != 100 {
		t.Errorf("partial result = %d, %v; want 100, nil", len(got), err)
	}
	// code != "0" (напр. помилка авторизації OKX) — порожньо, як і раніше
	got, err = paginatePositionsHistory(func(string) (string, []okxPosHistItem, error) {
		return "50111", nil, nil
	}, 0, 0)
	if err != nil || len(got) != 0 {
		t.Errorf("non-zero code: %d, %v", len(got), err)
	}
}

func TestPaginatePositionsHistory_NoInfiniteLoop(t *testing.T) {
	// >100 записів з ОДНАКОВИМ uTime: курсор не рухається — цикл має зупинитись
	items := genHistory(150, 1_800_000_000_000, 0)
	f := &fakeOKXHistory{items: items}
	if _, err := paginatePositionsHistory(f.fetch, 0, 0); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) > 3 {
		t.Errorf("pages = %d, expected loop guard to stop early", len(f.calls))
	}
}

func TestHistoryStartMs(t *testing.T) {
	now := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	if got, want := HistoryStartMs(NewOKX(), now), now.Add(-okxHistoryLookback).UnixMilli(); got != want {
		t.Errorf("OKX start = %d, want %d (full available history)", got, want)
	}
	// біржі без HistoryLookback — 90 днів, як і до фіксу
	if got, want := HistoryStartMs(NewBybit(), now), now.Add(-90*24*time.Hour).UnixMilli(); got != want {
		t.Errorf("Bybit start = %d, want %d (unchanged 90 days)", got, want)
	}
}
