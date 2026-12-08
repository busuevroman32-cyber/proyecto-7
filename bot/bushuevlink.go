package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"time"
)

var bushuevSecret = []byte("BUSH-PROXY-SUB-2026-Z9K7QM3XDF6HRWT8NC5J")

func CreateBushuevActivationLink(days int) (string, error) {
	if days < 1 || days > 3650 {
		return "", fmt.Errorf("неверный срок")
	}
	nonceBytes := make([]byte, 8)
	if _, err := rand.Read(nonceBytes); err != nil {
		return "", err
	}
	nonce := hex.EncodeToString(nonceBytes)
	issued := time.Now().UnixMilli()
	payload := fmt.Sprintf("v1|%d|%d|%s", days, issued, nonce)
	encoded := base64.RawURLEncoding.EncodeToString([]byte(payload))
	mac := hmac.New(sha256.New, bushuevSecret)
	mac.Write([]byte(encoded))
	sig := hex.EncodeToString(mac.Sum(nil))
	return fmt.Sprintf("bushuevproxy://activate?t=%s.%s", encoded, sig), nil
}
