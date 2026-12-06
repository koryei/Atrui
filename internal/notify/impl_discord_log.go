package notify

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
)

// discordSuppressEmbeds stops Discord drawing a preview card under every link,
// which would bury the log.
const discordSuppressEmbeds = 1 << 2

type discordLog struct {
	webhook string
	client  *http.Client
}

func newDiscordLog(cfg Config) (LogSink, error) {
	u, err := url.Parse(cfg.WebhookURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, errors.New("discord: the log webhook must be a full webhook address")
	}
	return &discordLog{webhook: cfg.WebhookURL, client: httpClient(cfg)}, nil
}

func (l *discordLog) Send(ctx context.Context, content string) error {
	body := map[string]any{
		"username": "Atrui",
		"content":  truncate(content, MaxLogMessage),
		// No pings: task titles and test output must never notify a server.
		"allowed_mentions": map[string]any{"parse": []string{}},
		"flags":            discordSuppressEmbeds,
	}
	if err := callJSON(ctx, l.client, http.MethodPost, l.webhook, nil, body, nil); err != nil {
		return fmt.Errorf("discord: send log: %w", err)
	}
	return nil
}
