package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

type BotAPI struct {
	token  string
	client *http.Client
}

func NewBotAPI(token string) *BotAPI {
	return &BotAPI{token: token, client: &http.Client{Timeout: 40 * time.Second}}
}

type Update struct {
	UpdateID      int            `json:"update_id"`
	Message       *Message       `json:"message"`
	PreCheckout   *PreCheckout   `json:"pre_checkout_query"`
	CallbackQuery *CallbackQuery `json:"callback_query"`
}

type Message struct {
	MessageID     int                `json:"message_id"`
	From          *User              `json:"from"`
	Chat          Chat               `json:"chat"`
	Text          string             `json:"text"`
	SuccessfulPay *SuccessfulPayment `json:"successful_payment"`
}

type User struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	Username  string `json:"username"`
}

type Chat struct {
	ID int64 `json:"id"`
}

type PreCheckout struct {
	ID             string `json:"id"`
	From           User   `json:"from"`
	Currency       string `json:"currency"`
	TotalAmount    int    `json:"total_amount"`
	InvoicePayload string `json:"invoice_payload"`
}

type CallbackQuery struct {
	ID      string   `json:"id"`
	From    User     `json:"from"`
	Message *Message `json:"message"`
	Data    string   `json:"data"`
}

type SuccessfulPayment struct {
	Currency                string `json:"currency"`
	TotalAmount             int    `json:"total_amount"`
	InvoicePayload          string `json:"invoice_payload"`
	TelegramPaymentChargeID string `json:"telegram_payment_charge_id"`
	ProviderPaymentChargeID string `json:"provider_payment_charge_id"`
}

type LabeledPrice struct {
	Label  string `json:"label"`
	Amount int    `json:"amount"`
}

type InlineKeyboardMarkup struct {
	InlineKeyboard [][]InlineKeyboardButton `json:"inline_keyboard"`
}

type InlineKeyboardButton struct {
	Text         string `json:"text"`
	CallbackData string `json:"callback_data,omitempty"`
	URL          string `json:"url,omitempty"`
	Pay          bool   `json:"pay,omitempty"`
}

func (b *BotAPI) call(method string, payload any, out any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, "https://api.telegram.org/bot"+b.token+"/"+method, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	var env struct {
		OK          bool            `json:"ok"`
		Description string          `json:"description"`
		Result      json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("telegram %s: %w: %s", method, err, string(raw))
	}
	if !env.OK {
		return fmt.Errorf("telegram %s: %s", method, env.Description)
	}
	if out != nil && len(env.Result) > 0 {
		return json.Unmarshal(env.Result, out)
	}
	return nil
}

func (b *BotAPI) GetUpdates(offset int, timeout int) ([]Update, error) {
	var res []Update
	err := b.call("getUpdates", map[string]any{
		"offset":          offset,
		"timeout":         timeout,
		"allowed_updates": []string{"message", "pre_checkout_query", "callback_query"},
	}, &res)
	return res, err
}

func (b *BotAPI) SendMessage(chatID int64, text string, markup *InlineKeyboardMarkup) error {
	payload := map[string]any{"chat_id": chatID, "text": text}
	if markup != nil {
		payload["reply_markup"] = markup
	}
	return b.call("sendMessage", payload, nil)
}

func (b *BotAPI) AnswerCallback(id, text string) error {
	return b.call("answerCallbackQuery", map[string]any{"callback_query_id": id, "text": text}, nil)
}

func (b *BotAPI) SendInvoiceStars(chatID int64, title, description, payload string, price int) error {
	return b.call("sendInvoice", map[string]any{
		"chat_id":     chatID,
		"title":       title,
		"description": description,
		"payload":     payload,
		"currency":    "XTR",
		"prices":      []LabeledPrice{{Label: "Подписка", Amount: price}},
	}, nil)
}

func (b *BotAPI) AnswerPreCheckout(queryID string, ok bool, errMsg string) error {
	payload := map[string]any{"pre_checkout_query_id": queryID, "ok": ok}
	if !ok && errMsg != "" {
		payload["error_message"] = errMsg
	}
	return b.call("answerPreCheckoutQuery", payload, nil)
}
