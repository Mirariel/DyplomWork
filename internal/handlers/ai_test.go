package handlers

import (
	"encoding/json"
	"testing"
)

func TestAIResponse_ReplyTextSkipsThinking(t *testing.T) {
	var r aiResponse
	raw := `{"content":[{"type":"thinking","thinking":""},{"type":"text","text":"Cut losses earlier."}],"stop_reason":"end_turn"}`
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		t.Fatal(err)
	}
	got, err := r.replyText()
	if err != nil || got != "Cut losses earlier." {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestAIResponse_ReplyTextErrors(t *testing.T) {
	cases := map[string]string{
		"api error":     `{"type":"error","error":{"message":"invalid x-api-key"}}`,
		"refusal":       `{"content":[],"stop_reason":"refusal"}`,
		"thinking only": `{"content":[{"type":"thinking","thinking":""}],"stop_reason":"max_tokens"}`,
	}
	for name, raw := range cases {
		var r aiResponse
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			t.Fatal(err)
		}
		if _, err := r.replyText(); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}
