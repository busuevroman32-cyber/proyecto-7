package main

import (
	"fmt"
	"os"
	"strconv"
)

type Plan struct {
	Code       string
	Title      string
	Days       int
	StarsPrice int
	RubPrice   int
}

type CoinPack struct {
	Code       string
	Title      string
	Amount     int
	StarsPrice int
	RubPrice   int
}

type Config struct {
	BotToken          string
	YooKassaShopID    string
	YooKassaSecretKey string
	PublicBaseURL     string
	ListenAddr        string
	DataFile          string
	AppName           string
	StarsPlans        []Plan
	SBPPlans          []Plan
	CoinPacks         []CoinPack
}

func LoadConfig() (Config, error) {
	cfg := Config{
		BotToken:          os.Getenv("BOT_TOKEN"),
		YooKassaShopID:    os.Getenv("YOOKASSA_SHOP_ID"),
		YooKassaSecretKey: os.Getenv("YOOKASSA_SECRET_KEY"),
		PublicBaseURL:     os.Getenv("PUBLIC_BASE_URL"),
		ListenAddr:        getenv("LISTEN_ADDR", ":8080"),
		DataFile:          getenv("DATA_FILE", "data/subscriptions.json"),
		AppName:           getenv("APP_NAME", "Bushuev Proxy"),
		StarsPlans: []Plan{
			{Code: "star_60", Title: "Подписка 2 месяца", Days: 60, StarsPrice: getenvInt("STARS_SUB_60", 50)},
			{Code: "star_180", Title: "Подписка 6 месяцев", Days: 180, StarsPrice: getenvInt("STARS_SUB_180", 100)},
			{Code: "star_365", Title: "Подписка 1 год", Days: 365, StarsPrice: getenvInt("STARS_SUB_365", 150)},
		},
		SBPPlans: []Plan{
			{Code: "sbp_60", Title: "Подписка 2 месяца", Days: 60, RubPrice: getenvInt("RUB_SUB_60", 50)},
			{Code: "sbp_120", Title: "Подписка 4 месяца", Days: 120, RubPrice: getenvInt("RUB_SUB_120", 100)},
			{Code: "sbp_365", Title: "Подписка 1 год", Days: 365, RubPrice: getenvInt("RUB_SUB_365", 225)},
		},
		CoinPacks: []CoinPack{
			{Code: "coins_10000", Title: "10 000 коинов", Amount: 10000, StarsPrice: getenvInt("STARS_COINS_10000", 50), RubPrice: getenvInt("RUB_COINS_10000", 50)},
			{Code: "coins_50000", Title: "50 000 коинов", Amount: 50000, StarsPrice: getenvInt("STARS_COINS_50000", 200), RubPrice: getenvInt("RUB_COINS_50000", 200)},
			{Code: "coins_100000", Title: "100 000 коинов", Amount: 100000, StarsPrice: getenvInt("STARS_COINS_100000", 350), RubPrice: getenvInt("RUB_COINS_100000", 350)},
		},
	}
	if cfg.BotToken == "" {
		return cfg, fmt.Errorf("BOT_TOKEN не задан")
	}
	return cfg, nil
}

func (c Config) SBPEnabled() bool {
	return c.YooKassaShopID != "" && c.YooKassaSecretKey != "" && c.PublicBaseURL != ""
}

func (c Config) PlanByCode(code string) (Plan, bool) {
	for _, p := range c.StarsPlans {
		if p.Code == code {
			return p, true
		}
	}
	for _, p := range c.SBPPlans {
		if p.Code == code {
			return p, true
		}
	}
	// back-compat for old order codes
	switch code {
	case "sub_30", "sub_60", "star_60", "sbp_60":
		return Plan{Code: code, Title: "Подписка 2 месяца", Days: 60, StarsPrice: 50, RubPrice: 50}, true
	case "sub_90", "sub_180", "star_180":
		return Plan{Code: code, Title: "Подписка 6 месяцев", Days: 180, StarsPrice: 100, RubPrice: 100}, true
	case "sub_120", "sbp_120":
		return Plan{Code: code, Title: "Подписка 4 месяца", Days: 120, RubPrice: 100}, true
	case "sub_365", "star_365", "sbp_365":
		return Plan{Code: code, Title: "Подписка 1 год", Days: 365, StarsPrice: 150, RubPrice: 225}, true
	}
	return Plan{}, false
}

func (c Config) CoinByCode(code string) (CoinPack, bool) {
	for _, p := range c.CoinPacks {
		if p.Code == code {
			return p, true
		}
	}
	return CoinPack{}, false
}

func getenv(key, def string) string {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	return v
}

func getenvInt(key string, def int) int {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}
