package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

type YooKassa struct {
	shopID    string
	secretKey string
	client    *http.Client
}

func NewYooKassa(shopID, secretKey string) *YooKassa {
	return &YooKassa{shopID: shopID, secretKey: secretKey, client: &http.Client{Timeout: 20 * time.Second}}
}

type YooPayment struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Paid   bool   `json:"paid"`
	Amount struct {
		Value    string `json:"value"`
		Currency string `json:"currency"`
	} `json:"amount"`
	Confirmation struct {
		Type            string `json:"type"`
		ConfirmationURL string `json:"confirmation_url"`
	} `json:"confirmation"`
	Metadata map[string]string `json:"metadata"`
}

func (y *YooKassa) CreateSBPPayment(amountRub int, description, returnURL string, metadata map[string]string) (*YooPayment, error) {
	payload := map[string]any{
		"amount": map[string]any{
			"value":    fmt.Sprintf("%d.00", amountRub),
			"currency": "RUB",
		},
		"capture":             true,
		"confirmation":        map[string]any{"type": "redirect", "return_url": returnURL},
		"description":         description,
		"payment_method_data": map[string]any{"type": "sbp"},
		"metadata":            metadata,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, "https://api.yookassa.ru/v3/payments", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotence-Key", fmt.Sprintf("%s-%d", metadata["user_id"], time.Now().UnixNano()))
	auth := base64.StdEncoding.EncodeToString([]byte(y.shopID + ":" + y.secretKey))
	req.Header.Set("Authorization", "Basic "+auth)

	resp, err := y.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("yookassa: %s: %s", resp.Status, string(raw))
	}
	var p YooPayment
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

func (y *YooKassa) GetPayment(id string) (*YooPayment, error) {
	req, err := http.NewRequest(http.MethodGet, "https://api.yookassa.ru/v3/payments/"+id, nil)
	if err != nil {
		return nil, err
	}
	auth := base64.StdEncoding.EncodeToString([]byte(y.shopID + ":" + y.secretKey))
	req.Header.Set("Authorization", "Basic "+auth)
	resp, err := y.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("yookassa: %s: %s", resp.Status, string(raw))
	}
	var p YooPayment
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	return &p, nil
}
