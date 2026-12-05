// Package scheduler запускає фонові задачі з фіксованим інтервалом.
//
// Всі задачі отримують context і зупиняються при його скасуванні —
// graceful shutdown main.go автоматично зупиняє і scheduler.
//
// Щоб додати нову задачу достатньо одного виклику Register в main.go,
// без змін в самому scheduler.
package scheduler

import (
	"context"
	"log/slog"
	"time"

	"github.com/okochadmytro/tradetracker/internal/lock"
	"github.com/okochadmytro/tradetracker/internal/metrics"
)

// Job описує одну фонову задачу.
type Job struct {
	// Name використовується лише для логів
	Name     string
	Interval time.Duration
	// Fn викликається кожен Interval. Якщо виконання довше за Interval —
	// наступний тік пропускається (ticker не акумулює ticks).
	Fn func(ctx context.Context)
	// Exclusive — задача змінює спільний стан (ордери, боти, синк): серед усіх
	// копій сервісу вона виконується не частіше ніж раз на Interval і ніколи
	// одночасно (див. WithLocker). Без Locker — як звичайна задача.
	Exclusive bool
}

// Scheduler керує набором фонових задач.
type Scheduler struct {
	jobs    []Job
	logger  *slog.Logger
	locker  lock.Locker
	keyBase string
}

func New(logger *slog.Logger) *Scheduler {
	return &Scheduler{logger: logger}
}

// WithLocker вмикає lock для задач з Exclusive. service — префікс ключа
// (`tt:job:<service>:<job>`), щоб однойменні задачі різних сервісів не заважали.
func (s *Scheduler) WithLocker(l lock.Locker, service string) *Scheduler {
	s.locker = l
	s.keyBase = "tt:job:" + service + ":"
	return s
}

// Register додає задачі до scheduler.
// Викликати до Start.
func (s *Scheduler) Register(jobs ...Job) {
	s.jobs = append(s.jobs, jobs...)
}

// Start запускає всі зареєстровані задачі в окремих goroutines.
// Повертає одразу. Зупиняється коли ctx скасовано.
func (s *Scheduler) Start(ctx context.Context) {
	for _, job := range s.jobs {
		go s.run(ctx, job)
	}
	s.logger.Info("scheduler: started", "jobs", len(s.jobs))
}

func (s *Scheduler) run(ctx context.Context, job Job) {
	ticker := time.NewTicker(job.Interval)
	defer ticker.Stop()

	s.logger.Info("scheduler: job registered", "job", job.Name, "interval", job.Interval)

	for {
		select {
		case <-ctx.Done():
			s.logger.Info("scheduler: job stopped", "job", job.Name)
			return
		case <-ticker.C:
			s.logger.Debug("scheduler: running job", "job", job.Name)
			s.runOnce(ctx, job)
		}
	}
}

// runOnce виконує задачу один раз; Exclusive — під lock на 90% інтервалу
// (запас, щоб наступний тік тієї ж копії не впирався у власний ключ).
func (s *Scheduler) runOnce(ctx context.Context, job Job) {
	timed := func(ctx context.Context) {
		t := time.Now()
		job.Fn(ctx)
		metrics.SchedulerJobDuration.WithLabelValues(job.Name).Observe(time.Since(t).Seconds())
	}
	if !job.Exclusive || s.locker == nil {
		timed(ctx)
		return
	}
	ran, err := s.locker.TryRun(ctx, s.keyBase+job.Name, job.Interval*9/10, timed)
	switch {
	case err != nil && !ran:
		// Redis недоступний: краще пропустити тік, ніж ризикувати подвійними
		// ордерами з двох копій. Наступний тік спробує знову.
		s.logger.Warn("scheduler: lock unavailable, job skipped", "job", job.Name, "error", err)
	case err != nil:
		s.logger.Warn("scheduler: lock release failed", "job", job.Name, "error", err)
	case !ran:
		s.logger.Debug("scheduler: job is running elsewhere, skipped", "job", job.Name)
	}
}
