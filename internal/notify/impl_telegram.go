package notify

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const telegramAPI = "https://api.telegram.org"

// telegramNotifier sends alerts as a bot message to one chat and reads replies
// with the Bot API's getUpdates. A human answers by using Telegram's "Reply"
// on the alert message.
//
// getUpdates cannot be used while the bot has a webhook set, so the bot used
// here should be dedicated to Atrui.
type telegramNotifier struct {
	token  string
	chatID string
	api    string
	client *http.Client
	// allowed, when not empty, is the only people whose replies are obeyed.
	// Empty means a private chat, where the only person who can reply is the
	// owner.
	allowed map[int64]bool
}

func newTelegram(cfg Config) (Notifier, error) {
	if cfg.BotToken == "" || cfg.ChatID == "" {
		return nil, errors.New("telegram: BotToken and ChatID are both required")
	}
	api := cfg.APIBase
	if api == "" {
		api = telegramAPI
	}
	return &telegramNotifier{
		token: cfg.BotToken, chatID: cfg.ChatID, api: strings.TrimRight(api, "/"),
		client: httpClient(cfg), allowed: allowedNumbers(cfg.AllowedUserIDs),
	}, nil
}

// endpoint builds the method address. The token is part of the path, which is
// why errors from it always pass through scrub.
func (n *telegramNotifier) endpoint(method string) string {
	return n.api + "/bot" + n.token + "/" + method
}

func (n *telegramNotifier) AlertHuman(ctx context.Context, alert Alert) (string, error) {
	if err := validateAlert(alert); err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidAlert, err)
	}
	body := map[string]any{
		"chat_id":                  n.chatID,
		"text":                     truncate(alertText(alert), 4096),
		"disable_web_page_preview": true,
	}
	var answer struct {
		OK     bool `json:"ok"`
		Result struct {
			MessageID int64 `json:"message_id"`
		} `json:"result"`
	}
	if err := callJSON(ctx, n.client, http.MethodPost, n.endpoint("sendMessage"), nil, body, &answer); err != nil {
		return "", fmt.Errorf("telegram: send alert: %w", err)
	}
	if !answer.OK || answer.Result.MessageID == 0 {
		return "", errors.New("telegram: send alert: the answer did not include a message ID")
	}
	return "telegram:" + n.chatID + ":" + strconv.FormatInt(answer.Result.MessageID, 10), nil
}

type telegramUpdates struct {
	OK     bool `json:"ok"`
	Result []struct {
		Message *struct {
			MessageID int64  `json:"message_id"`
			Date      int64  `json:"date"`
			Text      string `json:"text"`
			Chat      struct {
				ID int64 `json:"id"`
			} `json:"chat"`
			From struct {
				ID    int64 `json:"id"`
				IsBot bool  `json:"is_bot"`
			} `json:"from"`
			ReplyTo *struct {
				MessageID int64 `json:"message_id"`
			} `json:"reply_to_message"`
		} `json:"message"`
	} `json:"result"`
}

func (n *telegramNotifier) PollReply(ctx context.Context, alertID string) (*Reply, error) {
	chat, messageID, ok := parseAlertID(alertID, "telegram")
	if !ok || chat != n.chatID {
		return nil, fmt.Errorf("%w: %q", ErrUnknownAlert, alertID)
	}
	alertMessage, err := strconv.ParseInt(messageID, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("%w: %q", ErrUnknownAlert, alertID)
	}
	chatNumber, err := strconv.ParseInt(chat, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("%w: %q", ErrUnknownAlert, alertID)
	}

	address := n.endpoint("getUpdates") + "?limit=100&allowed_updates=" + url.QueryEscape(`["message"]`)
	var updates telegramUpdates
	if err := callJSON(ctx, n.client, http.MethodGet, address, nil, nil, &updates); err != nil {
		return nil, fmt.Errorf("telegram: read replies: %w", err)
	}
	for _, u := range updates.Result {
		m := u.Message
		if m == nil || m.From.IsBot || m.Chat.ID != chatNumber || m.ReplyTo == nil || m.ReplyTo.MessageID != alertMessage {
			continue
		}
		// A reply is an instruction. In a group chat anyone present can post,
		// so only the people named here may give one.
		if len(n.allowed) > 0 && !n.allowed[m.From.ID] {
			continue
		}
		return &Reply{AlertID: alertID, Text: m.Text, ReceivedAt: time.Unix(m.Date, 0)}, nil
	}
	return nil, nil
}
