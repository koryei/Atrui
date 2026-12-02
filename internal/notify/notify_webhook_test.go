package notify

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// fakeChat is a stand-in for Discord's and Telegram's servers. It records what
// it was sent and answers with whatever the test configured.
type fakeChat struct {
	server   *httptest.Server
	requests atomic.Int32
	lastBody map[string]any
	lastAuth string
	// answers by "METHOD path"
	answers map[string]string
}

func newFakeChat(t *testing.T, answers map[string]string) *fakeChat {
	t.Helper()
	f := &fakeChat{answers: answers}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.requests.Add(1)
		f.lastAuth = r.Header.Get("Authorization")
		if data, _ := io.ReadAll(r.Body); len(data) > 0 {
			f.lastBody = nil
			json.Unmarshal(data, &f.lastBody)
		}
		answer, ok := f.answers[r.Method+" "+r.URL.Path]
		if !ok {
			http.Error(w, "no such route", http.StatusNotFound)
			return
		}
		if strings.HasPrefix(answer, "STATUS ") {
			http.Error(w, "denied", 401)
			return
		}
		w.Write([]byte(answer))
	}))
	t.Cleanup(f.server.Close)
	return f
}

func failedTicket() Alert {
	return Alert{Kind: KindTicketFailed, TicketID: "T-7", Message: "failed 3 times: tests are red"}
}

func TestDiscordAlertDisablesPingsAndReturnsStableID(t *testing.T) {
	fake := newFakeChat(t, map[string]string{"POST /hook": `{"id":"555","channel_id":"777"}`})
	n, err := New(Config{Provider: ProviderDiscord, WebhookURL: fake.server.URL + "/hook"})
	if err != nil {
		t.Fatal(err)
	}

	id, err := n.AlertHuman(context.Background(), failedTicket())
	if err != nil {
		t.Fatal(err)
	}
	if id != "discord:777:555" {
		t.Errorf("id = %q, want discord:777:555", id)
	}
	content, _ := fake.lastBody["content"].(string)
	for _, want := range []string{"T-7", "tests are red", `"retry"`} {
		if !strings.Contains(content, want) {
			t.Errorf("message %q is missing %q", content, want)
		}
	}
	mentions, _ := fake.lastBody["allowed_mentions"].(map[string]any)
	if parse, ok := mentions["parse"].([]any); !ok || len(parse) != 0 {
		t.Errorf("allowed_mentions = %v; pings must be switched off", fake.lastBody["allowed_mentions"])
	}
}

func TestDiscordLongMessagesAreTruncated(t *testing.T) {
	fake := newFakeChat(t, map[string]string{"POST /hook": `{"id":"1","channel_id":"2"}`})
	n, _ := New(Config{Provider: ProviderDiscord, WebhookURL: fake.server.URL + "/hook"})

	alert := failedTicket()
	alert.Message = strings.Repeat("é", 5000)
	if _, err := n.AlertHuman(context.Background(), alert); err != nil {
		t.Fatal(err)
	}
	if content, _ := fake.lastBody["content"].(string); len([]rune(content)) > 2000 {
		t.Errorf("content has %d characters, Discord allows 2000", len([]rune(content)))
	}
}

func TestDiscordReplyIsFoundOnlyWhenHumanRepliesToTheAlert(t *testing.T) {
	messages := `[
	  {"id":"9","content":"retry","timestamp":"2026-01-01T10:00:00Z","author":{"bot":false},"message_reference":{"message_id":"555"}},
	  {"id":"8","content":"I am a bot echo","timestamp":"2026-01-01T09:59:00Z","author":{"bot":true},"message_reference":{"message_id":"555"}},
	  {"id":"7","content":"unrelated chatter","timestamp":"2026-01-01T09:58:00Z","author":{"bot":false}},
	  {"id":"6","content":"answer to another alert","timestamp":"2026-01-01T09:57:00Z","author":{"bot":false},"message_reference":{"message_id":"444"}}
	]`
	fake := newFakeChat(t, map[string]string{"GET /channels/777/messages": messages})
	n, _ := New(Config{Provider: ProviderDiscord, WebhookURL: fake.server.URL + "/hook", BotToken: "bot-secret", APIBase: fake.server.URL})

	reply, err := n.PollReply(context.Background(), "discord:777:555")
	if err != nil || reply == nil || reply.Text != "retry" || reply.ReceivedAt.IsZero() {
		t.Fatalf("reply %+v, err %v; want the human's 'retry'", reply, err)
	}
	if fake.lastAuth != "Bot bot-secret" {
		t.Errorf("Authorization = %q", fake.lastAuth)
	}

	if reply, err := n.PollReply(context.Background(), "discord:777:333"); reply != nil || err != nil {
		t.Errorf("an alert nobody answered: reply %+v, err %v; want nil, nil", reply, err)
	}
}

func TestDiscordWithoutBotTokenIsSendOnly(t *testing.T) {
	fake := newFakeChat(t, nil)
	n, _ := New(Config{Provider: ProviderDiscord, WebhookURL: fake.server.URL + "/hook"})

	reply, err := n.PollReply(context.Background(), "discord:777:555")
	if reply != nil || err != nil || fake.requests.Load() != 0 {
		t.Errorf("reply %v, err %v, %d requests; want nil, nil and no network use", reply, err, fake.requests.Load())
	}
	if _, err := n.PollReply(context.Background(), "garbage"); !errors.Is(err, ErrUnknownAlert) {
		t.Errorf("garbage id: err = %v, want ErrUnknownAlert", err)
	}
}

func TestTelegramAlertAndReply(t *testing.T) {
	updates := `{"ok":true,"result":[
	  {"update_id":1,"message":{"message_id":20,"date":1700000100,"text":"retry","chat":{"id":-1001},"from":{"is_bot":false},"reply_to_message":{"message_id":9}}},
	  {"update_id":2,"message":{"message_id":21,"date":1700000200,"text":"wrong chat","chat":{"id":-2002},"from":{"is_bot":false},"reply_to_message":{"message_id":9}}},
	  {"update_id":3,"message":{"message_id":22,"date":1700000300,"text":"bot noise","chat":{"id":-1001},"from":{"is_bot":true},"reply_to_message":{"message_id":9}}},
	  {"update_id":4,"message":{"message_id":23,"date":1700000400,"text":"other alert","chat":{"id":-1001},"from":{"is_bot":false},"reply_to_message":{"message_id":5}}}
	]}`
	fake := newFakeChat(t, map[string]string{
		"POST /botTOKEN123/sendMessage": `{"ok":true,"result":{"message_id":9}}`,
		"GET /botTOKEN123/getUpdates":   updates,
	})
	n, err := New(Config{Provider: ProviderTelegram, BotToken: "TOKEN123", ChatID: "-1001", APIBase: fake.server.URL})
	if err != nil {
		t.Fatal(err)
	}

	id, err := n.AlertHuman(context.Background(), failedTicket())
	if err != nil || id != "telegram:-1001:9" {
		t.Fatalf("id %q, err %v; want telegram:-1001:9", id, err)
	}
	if fake.lastBody["chat_id"] != "-1001" || !strings.Contains(fake.lastBody["text"].(string), "T-7") {
		t.Errorf("sent body = %v", fake.lastBody)
	}

	reply, err := n.PollReply(context.Background(), id)
	if err != nil || reply == nil || reply.Text != "retry" || reply.ReceivedAt.Unix() != 1700000100 {
		t.Errorf("reply %+v, err %v; want the human's 'retry' from the right chat", reply, err)
	}
	if reply, _ := n.PollReply(context.Background(), "telegram:-1001:77"); reply != nil {
		t.Errorf("reply %+v for an unanswered alert, want nil", reply)
	}
	if _, err := n.PollReply(context.Background(), "telegram:-9999:9"); !errors.Is(err, ErrUnknownAlert) {
		t.Errorf("alert from another chat: err = %v, want ErrUnknownAlert", err)
	}
}

func TestSecretsNeverAppearInErrors(t *testing.T) {
	// A closed server makes every request fail with a network error that Go
	// would normally decorate with the full address, secret included.
	dead := httptest.NewServer(http.NotFoundHandler())
	address := dead.URL
	dead.Close()

	discord, _ := New(Config{Provider: ProviderDiscord, WebhookURL: address + "/webhooks/1/SECRET-WEBHOOK-TOKEN"})
	telegram, _ := New(Config{Provider: ProviderTelegram, BotToken: "123:SECRET-BOT-TOKEN", ChatID: "1", APIBase: address})

	for name, n := range map[string]Notifier{"discord": discord, "telegram": telegram} {
		_, err := n.AlertHuman(context.Background(), failedTicket())
		if err == nil {
			t.Fatalf("%s: expected a network error", name)
		}
		if strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s: the error leaks a secret: %v", name, err)
		}
	}
}

func TestHTTPErrorsAreReported(t *testing.T) {
	fake := newFakeChat(t, map[string]string{"POST /hook": "STATUS 401"})
	n, _ := New(Config{Provider: ProviderDiscord, WebhookURL: fake.server.URL + "/hook"})

	_, err := n.AlertHuman(context.Background(), failedTicket())
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("err = %v, want it to mention HTTP 401", err)
	}
}

func TestChatProvidersValidateTheirConfig(t *testing.T) {
	bad := map[string]Config{
		"discord without address":   {Provider: ProviderDiscord},
		"discord with junk address": {Provider: ProviderDiscord, WebhookURL: "not a url"},
		"telegram without token":    {Provider: ProviderTelegram, ChatID: "1"},
		"telegram without chat":     {Provider: ProviderTelegram, BotToken: "t"},
	}
	for name, cfg := range bad {
		if _, err := New(cfg); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestInvalidAlertsAreRejectedBeforeAnyNetworkCall(t *testing.T) {
	fake := newFakeChat(t, nil)
	n, _ := New(Config{Provider: ProviderDiscord, WebhookURL: fake.server.URL + "/hook"})
	if _, err := n.AlertHuman(context.Background(), Alert{Kind: "gossip", Message: "hi"}); !errors.Is(err, ErrInvalidAlert) {
		t.Errorf("err = %v, want ErrInvalidAlert", err)
	}
	if fake.requests.Load() != 0 {
		t.Error("an invalid alert reached the network")
	}
}
