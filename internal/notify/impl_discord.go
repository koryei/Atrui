package notify

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const discordAPI = "https://discord.com/api/v10"

// discordNotifier sends alerts through a Discord webhook and, when a bot token
// is configured, reads replies from the channel.
//
// Webhooks can only send. To read replies Discord requires a bot that is a
// member of the channel with permission to read it, which is why the token is
// optional: without it the notifier still alerts, it just never sees an answer.
type discordNotifier struct {
	webhook  string
	botToken string
	api      string
	client   *http.Client
	// allowed, when not empty, is the only people whose replies are obeyed.
	// Empty means a private channel where whoever can post is the owner.
	allowed map[string]bool
}

func newDiscord(cfg Config) (Notifier, error) {
	u, err := url.Parse(cfg.WebhookURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, errors.New("discord: WebhookURL must be a full webhook address")
	}
	api := cfg.APIBase
	if api == "" {
		api = discordAPI
	}
	return &discordNotifier{
		webhook: cfg.WebhookURL, botToken: cfg.BotToken, api: strings.TrimRight(api, "/"),
		client: httpClient(cfg), allowed: allowedSet(cfg.AllowedUserIDs),
	}, nil
}

func (n *discordNotifier) AlertHuman(ctx context.Context, alert Alert) (string, error) {
	if err := validateAlert(alert); err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidAlert, err)
	}
	// wait=true makes Discord answer with the created message, whose ID we need.
	body := map[string]any{
		"username": "Atrui",
		"embeds":   []any{discordEmbed(alertCard(alert))},
		// An empty "parse" list switches off @everyone and @role pings, so
		// nothing a ticket says can ping the whole server.
		"allowed_mentions": map[string]any{"parse": []string{}},
	}
	var created struct {
		ID        string `json:"id"`
		ChannelID string `json:"channel_id"`
	}
	if err := callJSON(ctx, n.client, http.MethodPost, n.webhook+"?wait=true", nil, body, &created); err != nil {
		return "", fmt.Errorf("discord: send alert: %w", err)
	}
	if created.ID == "" || created.ChannelID == "" {
		return "", errors.New("discord: send alert: the answer did not include a message ID")
	}
	return "discord:" + created.ChannelID + ":" + created.ID, nil
}

// discordMessage is the part of a Discord message that we read.
type discordMessage struct {
	ID        string `json:"id"`
	Content   string `json:"content"`
	Timestamp string `json:"timestamp"`
	Author    struct {
		ID  string `json:"id"`
		Bot bool   `json:"bot"`
	} `json:"author"`
	MessageReference *struct {
		MessageID string `json:"message_id"`
	} `json:"message_reference"`
}

func (n *discordNotifier) PollReply(ctx context.Context, alertID string) (*Reply, error) {
	channel, messageID, ok := parseAlertID(alertID, "discord")
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownAlert, alertID)
	}
	if n.botToken == "" {
		return nil, nil // send-only: there is no way to read replies
	}

	address := fmt.Sprintf("%s/channels/%s/messages?after=%s&limit=50", n.api, url.PathEscape(channel), url.QueryEscape(messageID))
	var messages []discordMessage
	err := callJSON(ctx, n.client, http.MethodGet, address, map[string]string{"Authorization": "Bot " + n.botToken}, nil, &messages)
	if err != nil {
		return nil, fmt.Errorf("discord: read replies: %w", err)
	}
	// Discord lists newest first; the first answer is the oldest match.
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if m.Author.Bot || m.MessageReference == nil || m.MessageReference.MessageID != messageID {
			continue
		}
		// A reply is an instruction. In a channel where more than the owner can
		// post, only the people named here may give one.
		if len(n.allowed) > 0 && !n.allowed[m.Author.ID] {
			continue
		}
		at, _ := time.Parse(time.RFC3339, m.Timestamp)
		return &Reply{AlertID: alertID, Text: m.Content, ReceivedAt: at}, nil
	}
	return nil, nil
}

// parseAlertID splits "provider:chat:message" and checks the provider prefix.
func parseAlertID(alertID, provider string) (chat, message string, ok bool) {
	parts := strings.Split(alertID, ":")
	if len(parts) != 3 || parts[0] != provider || parts[1] == "" || parts[2] == "" {
		return "", "", false
	}
	return parts[1], parts[2], true
}
