package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type Subscription struct {
	UserID    int64     `json:"user_id"`
	Plan      string    `json:"plan"`
	ActiveTo  time.Time `json:"active_to"`
	UpdatedAt time.Time `json:"updated_at"`
	Link      string    `json:"link,omitempty"`
	AccountID string    `json:"account_id,omitempty"`
}

type Order struct {
	ID        string    `json:"id"`
	UserID    int64     `json:"user_id"`
	ChatID    int64     `json:"chat_id"`
	Product   string    `json:"product"`
	Title     string    `json:"title"`
	Method    string    `json:"method"` // stars/sbp
	Amount    int       `json:"amount"`
	Currency  string    `json:"currency"`
	Days      int       `json:"days,omitempty"`
	Coins     int       `json:"coins,omitempty"`
	AccountID string    `json:"account_id,omitempty"`
	Status    string    `json:"status"` // pending/paid
	Link      string    `json:"link,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	PaidAt    time.Time `json:"paid_at,omitempty"`
}

type Store struct {
	mu   sync.Mutex
	path string
	Data struct {
		Subscriptions []Subscription `json:"subscriptions"`
		Orders        []Order        `json:"orders"`
	}
}

func NewStore(path string) (*Store, error) {
	s := &Store{path: path}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) load() error {
	b, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if len(b) == 0 {
		return nil
	}
	// back-compat: old format was []Subscription
	var list []Subscription
	if err := json.Unmarshal(b, &list); err == nil && len(list) > 0 && list[0].UserID != 0 {
		s.Data.Subscriptions = list
		return nil
	}
	return json.Unmarshal(b, &s.Data)
}

func (s *Store) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s.Data, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *Store) Grant(userID int64, plan string, days int, link, accountID string) (Subscription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	base := now
	idx := -1
	for i, cur := range s.Data.Subscriptions {
		if cur.UserID == userID {
			idx = i
			if cur.ActiveTo.After(now) {
				base = cur.ActiveTo
			}
			break
		}
	}
	sub := Subscription{UserID: userID, Plan: plan, ActiveTo: base.Add(time.Duration(days) * 24 * time.Hour), UpdatedAt: now, Link: link, AccountID: accountID}
	if idx >= 0 {
		s.Data.Subscriptions[idx] = sub
	} else {
		s.Data.Subscriptions = append(s.Data.Subscriptions, sub)
	}
	return sub, s.saveLocked()
}

func (s *Store) Get(userID int64) (Subscription, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sub := range s.Data.Subscriptions {
		if sub.UserID == userID {
			return sub, true
		}
	}
	return Subscription{}, false
}

func (s *Store) AddOrder(o Order) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Data.Orders = append(s.Data.Orders, o)
	return s.saveLocked()
}

func (s *Store) MarkOrderPaid(id string, link string) (Order, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, o := range s.Data.Orders {
		if o.ID == id {
			if o.Status == "paid" {
				return o, false, nil
			}
			s.Data.Orders[i].Status = "paid"
			s.Data.Orders[i].PaidAt = time.Now()
			if link != "" {
				s.Data.Orders[i].Link = link
			}
			return s.Data.Orders[i], true, s.saveLocked()
		}
	}
	return Order{}, false, nil
}

func (s *Store) GetOrder(id string) (Order, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range s.Data.Orders {
		if o.ID == id {
			return o, true
		}
	}
	return Order{}, false
}
