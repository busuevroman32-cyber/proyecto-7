package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

type PendingCoin struct {
	Pack      CoinPack
	AccountID string
}

type App struct {
	cfg     Config
	bot     *BotAPI
	store   *Store
	yoo     *YooKassa
	mu      sync.Mutex
	waitID  map[int64]CoinPack    // waiting for account ID input
	pending map[int64]PendingCoin // chosen account ID, ready to pay
}

func main() {
	cfg, err := LoadConfig()
	if err != nil {
		log.Fatal(err)
	}
	store, err := NewStore(cfg.DataFile)
	if err != nil {
		log.Fatalf("store: %v", err)
	}
	app := &App{cfg: cfg, bot: NewBotAPI(cfg.BotToken), store: store, waitID: map[int64]CoinPack{}, pending: map[int64]PendingCoin{}}
	if cfg.SBPEnabled() {
		app.yoo = NewYooKassa(cfg.YooKassaShopID, cfg.YooKassaSecretKey)
		go app.startHTTP()
	} else {
		log.Println("SBP (YooKassa) не настроен: будут доступны только Telegram Stars")
	}

	log.Println("Бот запущен")
	app.poll()
}

func (a *App) poll() {
	offset := 0
	for {
		updates, err := a.bot.GetUpdates(offset, 30)
		if err != nil {
			log.Println("getUpdates:", err)
			time.Sleep(3 * time.Second)
			continue
		}
		for _, u := range updates {
			offset = u.UpdateID + 1
			a.handleUpdate(u)
		}
	}
}

func (a *App) handleUpdate(u Update) {
	if u.PreCheckout != nil {
		a.handlePreCheckout(u.PreCheckout)
		return
	}
	if u.CallbackQuery != nil {
		a.handleCallback(u.CallbackQuery)
		return
	}
	if u.Message == nil {
		return
	}
	if u.Message.SuccessfulPay != nil {
		a.handleSuccessfulPayment(u.Message)
		return
	}
	text := strings.TrimSpace(u.Message.Text)
	chatID := u.Message.Chat.ID
	userID := u.Message.From.ID

	if strings.HasPrefix(text, "/start") || text == "/buy" {
		a.clearWait(userID)
		a.sendMainMenu(chatID)
		return
	}
	if text == "/status" {
		a.clearWait(userID)
		a.sendStatus(chatID, userID)
		return
	}
	if strings.HasPrefix(text, "/check") {
		a.clearWait(userID)
		a.handleCheck(chatID, userID, text)
		return
	}

	a.mu.Lock()
	pack, waiting := a.waitID[userID]
	a.mu.Unlock()
	if waiting && !strings.HasPrefix(text, "/") {
		accountID := strings.TrimSpace(text)
		if len(accountID) < 2 || len(accountID) > 64 {
			a.bot.SendMessage(chatID, "ID аккаунта слишком короткий или длинный. Введите ID/логин из приложения (2-64 символа).", nil)
			return
		}
		a.mu.Lock()
		delete(a.waitID, userID)
		a.pending[userID] = PendingCoin{Pack: pack, AccountID: accountID}
		a.mu.Unlock()
		a.sendCoinPayMenu(chatID, userID, pack, accountID)
		return
	}

	a.bot.SendMessage(chatID, "Команды:\n/buy — купить подписку или коины\n/status — статус подписки\n/check <payment_id> — проверить оплату СБП", nil)
}

func (a *App) clearWait(userID int64) {
	a.mu.Lock()
	delete(a.waitID, userID)
	delete(a.pending, userID)
	a.mu.Unlock()
}

func (a *App) sendMainMenu(chatID int64) {
	text := "Bushuev Proxy — оплата\n\nВыберите, что хотите купить:"
	markup := &InlineKeyboardMarkup{InlineKeyboard: [][]InlineKeyboardButton{
		{{Text: "🔐 Подписка", CallbackData: "menu_sub"}},
		{{Text: "🪙 Коины", CallbackData: "menu_coins"}},
		{{Text: "📄 Мой статус", CallbackData: "menu_status"}},
	}}
	a.bot.SendMessage(chatID, text, markup)
}

func (a *App) sendSubMenu(chatID int64) {
	rows := [][]InlineKeyboardButton{}
	rows = append(rows, []InlineKeyboardButton{{Text: "⭐ Оплата звёздами", CallbackData: "submethod:stars"}})
	if a.cfg.SBPEnabled() {
		rows = append(rows, []InlineKeyboardButton{{Text: "🏦 Оплата СБП (рубли)", CallbackData: "submethod:sbp"}})
	}
	rows = append(rows, []InlineKeyboardButton{{Text: "← Назад", CallbackData: "menu_back"}})
	msg := "Выберите способ оплаты подписки:\n\n⭐ Звёзды: 2 мес — 50⭐, 6 мес — 100⭐, 1 год — 150⭐\n🏦 СБП: 2 мес — 50₽, 4 мес — 100₽, 1 год — 225₽"
	if !a.cfg.SBPEnabled() {
		msg = "Выберите тариф (Telegram Stars):\n2 мес — 50⭐, 6 мес — 100⭐, 1 год — 150⭐"
	}
	a.bot.SendMessage(chatID, msg, &InlineKeyboardMarkup{InlineKeyboard: rows})
}

func (a *App) sendStarsSubMenu(chatID int64) {
	rows := [][]InlineKeyboardButton{}
	for _, p := range a.cfg.StarsPlans {
		label := fmt.Sprintf("%s — %d ⭐", p.Title, p.StarsPrice)
		rows = append(rows, []InlineKeyboardButton{{Text: label, CallbackData: "sub:" + p.Code}})
	}
	rows = append(rows, []InlineKeyboardButton{{Text: "← Назад", CallbackData: "menu_sub"}})
	a.bot.SendMessage(chatID, "Подписка за Telegram Stars:", &InlineKeyboardMarkup{InlineKeyboard: rows})
}

func (a *App) sendSBPSubMenu(chatID int64) {
	rows := [][]InlineKeyboardButton{}
	for _, p := range a.cfg.SBPPlans {
		label := fmt.Sprintf("%s — %d ₽", p.Title, p.RubPrice)
		rows = append(rows, []InlineKeyboardButton{{Text: label, CallbackData: "sub:" + p.Code}})
	}
	rows = append(rows, []InlineKeyboardButton{{Text: "← Назад", CallbackData: "menu_sub"}})
	a.bot.SendMessage(chatID, "Подписка по СБП (рубли):", &InlineKeyboardMarkup{InlineKeyboard: rows})
}

func (a *App) sendCoinsMenu(chatID int64) {
	rows := [][]InlineKeyboardButton{}
	for _, p := range a.cfg.CoinPacks {
		label := fmt.Sprintf("%s — %d ⭐ / %d ₽", p.Title, p.StarsPrice, p.RubPrice)
		rows = append(rows, []InlineKeyboardButton{{Text: label, CallbackData: "coins:" + p.Code}})
	}
	rows = append(rows, []InlineKeyboardButton{{Text: "← Назад", CallbackData: "menu_back"}})
	a.bot.SendMessage(chatID, "Выберите пакет коинов:", &InlineKeyboardMarkup{InlineKeyboard: rows})
}

func (a *App) sendStatus(chatID, userID int64) {
	sub, ok := a.store.Get(userID)
	if !ok || !sub.ActiveTo.After(time.Now()) {
		a.bot.SendMessage(chatID, fmt.Sprintf("Ваш Telegram ID: %d\n\nПодписка не активна. Оформить: /buy", userID), nil)
		return
	}
	msg := fmt.Sprintf("Ваш Telegram ID: %d\nПодписка активна до %s (%s)", userID, sub.ActiveTo.Format("02.01.2006 15:04 MST"), sub.Plan)
	if sub.Link != "" {
		msg += "\n\nСсылка активации (откройте в приложении):\n" + sub.Link
	}
	a.bot.SendMessage(chatID, msg, nil)
}

func (a *App) handleCallback(q *CallbackQuery) {
	chatID := q.Message.Chat.ID
	userID := q.From.ID
	data := q.Data

	switch {
	case data == "menu_back":
		a.bot.AnswerCallback(q.ID, "")
		a.sendMainMenu(chatID)
	case data == "menu_sub":
		a.bot.AnswerCallback(q.ID, "")
		a.sendSubMenu(chatID)
	case data == "submethod:stars":
		a.bot.AnswerCallback(q.ID, "")
		a.sendStarsSubMenu(chatID)
	case data == "submethod:sbp":
		a.bot.AnswerCallback(q.ID, "")
		a.sendSBPSubMenu(chatID)
	case data == "menu_coins":
		a.bot.AnswerCallback(q.ID, "")
		a.sendCoinsMenu(chatID)
	case data == "menu_status":
		a.bot.AnswerCallback(q.ID, "")
		a.sendStatus(chatID, userID)
	case strings.HasPrefix(data, "sub:"):
		code := strings.TrimPrefix(data, "sub:")
		plan, ok := a.cfg.PlanByCode(code)
		if !ok {
			a.bot.AnswerCallback(q.ID, "План не найден")
			return
		}
		a.bot.AnswerCallback(q.ID, "")
		a.sendPlanPayMenu(chatID, plan)
	case strings.HasPrefix(data, "coins:"):
		code := strings.TrimPrefix(data, "coins:")
		pack, ok := a.cfg.CoinByCode(code)
		if !ok {
			a.bot.AnswerCallback(q.ID, "Пакет не найден")
			return
		}
		a.bot.AnswerCallback(q.ID, "")
		a.mu.Lock()
		a.waitID[userID] = pack
		a.mu.Unlock()
		a.bot.SendMessage(chatID, fmt.Sprintf("Покупка: %s.\nВведите ваш ID аккаунта в Bushuev Proxy (логин/имя/ID, который показан в приложении).\n\nЭто нужно, чтобы зачислить коины на нужный аккаунт.", pack.Title), nil)
	case strings.HasPrefix(data, "paystars_sub:"):
		code := strings.TrimPrefix(data, "paystars_sub:")
		plan, ok := a.cfg.PlanByCode(code)
		if !ok {
			a.bot.AnswerCallback(q.ID, "План не найден")
			return
		}
		a.bot.AnswerCallback(q.ID, "")
		orderID := newOrderID("sub")
		payload := fmt.Sprintf("sub|%d|%s|%s", userID, plan.Code, orderID)
		if err := a.store.AddOrder(Order{ID: orderID, UserID: userID, ChatID: chatID, Product: plan.Code, Title: plan.Title, Method: "stars", Amount: plan.StarsPrice, Currency: "XTR", Days: plan.Days, Status: "pending", CreatedAt: time.Now()}); err != nil {
			log.Println("add order:", err)
		}
		if err := a.bot.SendInvoiceStars(chatID, plan.Title, fmt.Sprintf("Подписка на %d дней. После оплаты бот выдаст ссылку активации.", plan.Days), payload, plan.StarsPrice); err != nil {
			log.Println("sendInvoiceStars:", err)
			a.bot.SendMessage(chatID, "Не удалось создать счёт Stars: "+err.Error(), nil)
		}
	case strings.HasPrefix(data, "paysbp_sub:"):
		code := strings.TrimPrefix(data, "paysbp_sub:")
		plan, ok := a.cfg.PlanByCode(code)
		if !ok {
			a.bot.AnswerCallback(q.ID, "План не найден")
			return
		}
		a.bot.AnswerCallback(q.ID, "")
		a.createSBPSubscription(chatID, userID, plan)
	case strings.HasPrefix(data, "paystars_coins:"):
		code := strings.TrimPrefix(data, "paystars_coins:")
		pack, ok := a.cfg.CoinByCode(code)
		if !ok {
			a.bot.AnswerCallback(q.ID, "Пакет не найден")
			return
		}
		a.mu.Lock()
		pending, has := a.pending[userID]
		a.mu.Unlock()
		if !has || pending.Pack.Code != pack.Code || pending.AccountID == "" {
			a.bot.AnswerCallback(q.ID, "Сначала введите ID аккаунта")
			a.mu.Lock()
			a.waitID[userID] = pack
			a.mu.Unlock()
			a.bot.SendMessage(chatID, "Введите ID аккаунта в приложении для зачисления коинов:", nil)
			return
		}
		accountID := pending.AccountID
		a.bot.AnswerCallback(q.ID, "")
		orderID := newOrderID("coins")
		payload := fmt.Sprintf("coins|%d|%s|%s|%s", userID, pack.Code, orderID, url.QueryEscape(accountID))
		if err := a.store.AddOrder(Order{ID: orderID, UserID: userID, ChatID: chatID, Product: pack.Code, Title: pack.Title, Method: "stars", Amount: pack.StarsPrice, Currency: "XTR", Coins: pack.Amount, AccountID: accountID, Status: "pending", CreatedAt: time.Now()}); err != nil {
			log.Println("add order:", err)
		}
		if err := a.bot.SendInvoiceStars(chatID, pack.Title, fmt.Sprintf("Покупка %d коинов для аккаунта %s", pack.Amount, accountID), payload, pack.StarsPrice); err != nil {
			log.Println("sendInvoiceStars:", err)
			a.bot.SendMessage(chatID, "Не удалось создать счёт Stars: "+err.Error(), nil)
		}
	case strings.HasPrefix(data, "paysbp_coins:"):
		code := strings.TrimPrefix(data, "paysbp_coins:")
		pack, ok := a.cfg.CoinByCode(code)
		if !ok {
			a.bot.AnswerCallback(q.ID, "Пакет не найден")
			return
		}
		a.mu.Lock()
		pending, has := a.pending[userID]
		a.mu.Unlock()
		if !has || pending.Pack.Code != pack.Code || pending.AccountID == "" {
			a.bot.AnswerCallback(q.ID, "Сначала введите ID аккаунта")
			a.mu.Lock()
			a.waitID[userID] = pack
			a.mu.Unlock()
			a.bot.SendMessage(chatID, "Введите ID аккаунта в приложении для зачисления коинов:", nil)
			return
		}
		a.bot.AnswerCallback(q.ID, "")
		a.createSBPCoins(chatID, userID, pack, pending.AccountID)
	case strings.HasPrefix(data, "check:"):
		paymentID := strings.TrimPrefix(data, "check:")
		a.bot.AnswerCallback(q.ID, "Проверяю...")
		a.checkAndActivate(chatID, userID, paymentID)
	default:
		a.bot.AnswerCallback(q.ID, "Неизвестное действие")
	}
}

func (a *App) sendPlanPayMenu(chatID int64, plan Plan) {
	text := fmt.Sprintf("%s\nСрок: %d дней\n\nПосле оплаты бот пришлёт ссылку активации вида bushuevproxy://activate?... Её нужно открыть в приложении.", plan.Title, plan.Days)
	rows := [][]InlineKeyboardButton{}
	back := "menu_sub"
	if strings.HasPrefix(plan.Code, "star_") || plan.RubPrice == 0 {
		rows = append(rows, []InlineKeyboardButton{{Text: fmt.Sprintf("Оплатить Stars (%d ⭐)", plan.StarsPrice), CallbackData: "paystars_sub:" + plan.Code}})
		back = "submethod:stars"
	}
	if strings.HasPrefix(plan.Code, "sbp_") || plan.StarsPrice == 0 {
		if a.cfg.SBPEnabled() {
			rows = append(rows, []InlineKeyboardButton{{Text: fmt.Sprintf("Оплатить СБП (%d ₽)", plan.RubPrice), CallbackData: "paysbp_sub:" + plan.Code}})
		} else {
			text += "\n\nСБП сейчас не настроен."
		}
		back = "submethod:sbp"
	}
	rows = append(rows, []InlineKeyboardButton{{Text: "← Назад", CallbackData: back}})
	a.bot.SendMessage(chatID, text, &InlineKeyboardMarkup{InlineKeyboard: rows})
}

func (a *App) sendCoinPayMenu(chatID, userID int64, pack CoinPack, accountID string) {
	text := fmt.Sprintf("Покупка коинов\nПакет: %s\nID аккаунта: %s\n\nПосле оплаты бот подтвердит покупку для этого ID аккаунта.", pack.Title, accountID)
	rows := [][]InlineKeyboardButton{{{Text: fmt.Sprintf("Оплатить Stars (%d ⭐)", pack.StarsPrice), CallbackData: "paystars_coins:" + pack.Code}}}
	if a.cfg.SBPEnabled() {
		rows = append(rows, []InlineKeyboardButton{{Text: fmt.Sprintf("Оплатить СБП (%d ₽)", pack.RubPrice), CallbackData: "paysbp_coins:" + pack.Code}})
	}
	rows = append(rows, []InlineKeyboardButton{{Text: "Ввести другой ID", CallbackData: "coins:" + pack.Code}})
	rows = append(rows, []InlineKeyboardButton{{Text: "← Назад", CallbackData: "menu_coins"}})
	a.bot.SendMessage(chatID, text, &InlineKeyboardMarkup{InlineKeyboard: rows})
}

func newOrderID(prefix string) string {
	return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
}

func (a *App) handlePreCheckout(p *PreCheckout) {
	// sub|userID|planCode|orderID  OR  coins|userID|packCode|orderID|accountID
	parts := strings.Split(p.InvoicePayload, "|")
	if len(parts) < 4 {
		_ = a.bot.AnswerPreCheckout(p.ID, false, "Некорректный payload")
		return
	}
	kind := parts[0]
	uid, _ := strconv.ParseInt(parts[1], 10, 64)
	if uid != p.From.ID {
		_ = a.bot.AnswerPreCheckout(p.ID, false, "Пользователь не совпадает")
		return
	}
	if p.Currency != "XTR" {
		_ = a.bot.AnswerPreCheckout(p.ID, false, "Некорректная валюта")
		return
	}
	switch kind {
	case "sub":
		plan, ok := a.cfg.PlanByCode(parts[2])
		if !ok || plan.StarsPrice <= 0 || p.TotalAmount != plan.StarsPrice {
			_ = a.bot.AnswerPreCheckout(p.ID, false, "Некорректная сумма")
			return
		}
	case "coins":
		pack, ok := a.cfg.CoinByCode(parts[2])
		if !ok || p.TotalAmount != pack.StarsPrice || len(parts) < 5 || parts[4] == "" {
			_ = a.bot.AnswerPreCheckout(p.ID, false, "Некорректные данные заказа")
			return
		}
	default:
		_ = a.bot.AnswerPreCheckout(p.ID, false, "Неизвестный товар")
		return
	}
	if err := a.bot.AnswerPreCheckout(p.ID, true, ""); err != nil {
		log.Println("answerPreCheckout:", err)
	}
}

func (a *App) handleSuccessfulPayment(m *Message) {
	p := m.SuccessfulPay
	userID := m.From.ID
	parts := strings.Split(p.InvoicePayload, "|")
	if len(parts) < 4 {
		a.bot.SendMessage(m.Chat.ID, "Оплата получена, но payload повреждён. Напишите поддержку.", nil)
		return
	}
	kind := parts[0]
	orderID := parts[3]
	switch kind {
	case "sub":
		plan, ok := a.cfg.PlanByCode(parts[2])
		if !ok {
			a.bot.SendMessage(m.Chat.ID, "Оплата получена, но план не найден. Напишите поддержку.", nil)
			return
		}
		link, err := CreateBushuevActivationLink(plan.Days)
		if err != nil {
			log.Println("create link:", err)
			a.bot.SendMessage(m.Chat.ID, "Оплата получена, но не удалось создать ссылку активации. Напишите поддержку.", nil)
			return
		}
		sub, err := a.store.Grant(userID, plan.Code, plan.Days, link, "")
		if err != nil {
			log.Println("grant:", err)
		}
		_, _, _ = a.store.MarkOrderPaid(orderID, link)
		msg := fmt.Sprintf("✅ Оплата Stars получена.\nТариф: %s\nСрок: %d дней\nПодписка активна до: %s\n\nСсылка активации (откройте в приложении Bushuev Proxy):\n%s", plan.Title, plan.Days, sub.ActiveTo.Format("02.01.2006 15:04 MST"), link)
		a.bot.SendMessage(m.Chat.ID, msg, nil)
	case "coins":
		pack, ok := a.cfg.CoinByCode(parts[2])
		if !ok || len(parts) < 5 {
			a.bot.SendMessage(m.Chat.ID, "Оплата получена, но пакет не найден. Напишите поддержку.", nil)
			return
		}
		accountID, _ := url.QueryUnescape(parts[4])
		_, _, _ = a.store.MarkOrderPaid(orderID, "")
		msg := fmt.Sprintf("✅ Оплата Stars получена.\nПакет: %s (%d коинов)\nID аккаунта: %s\n\nЗаявка принята. Сохраните ID аккаунта для подтверждения зачисления.", pack.Title, pack.Amount, accountID)
		a.bot.SendMessage(m.Chat.ID, msg, nil)
	default:
		a.bot.SendMessage(m.Chat.ID, "Оплата получена, но тип заказа неизвестен.", nil)
	}
}

func (a *App) createSBPSubscription(chatID, userID int64, plan Plan) {
	if !a.cfg.SBPEnabled() || a.yoo == nil {
		a.bot.SendMessage(chatID, "СБП не настроен.", nil)
		return
	}
	orderID := newOrderID("sub")
	returnURL := strings.TrimRight(a.cfg.PublicBaseURL, "/") + "/return?order=" + orderID
	meta := map[string]string{
		"user_id":  strconv.FormatInt(userID, 10),
		"chat_id":  strconv.FormatInt(chatID, 10),
		"kind":     "sub",
		"plan":     plan.Code,
		"days":     strconv.Itoa(plan.Days),
		"order_id": orderID,
	}
	payment, err := a.yoo.CreateSBPPayment(plan.RubPrice, fmt.Sprintf("%s на %d дней", plan.Title, plan.Days), returnURL, meta)
	if err != nil {
		log.Println("createSBPPayment:", err)
		a.bot.SendMessage(chatID, "Не удалось создать платёж СБП: "+err.Error(), nil)
		return
	}
	_ = a.store.AddOrder(Order{ID: payment.ID, UserID: userID, ChatID: chatID, Product: plan.Code, Title: plan.Title, Method: "sbp", Amount: plan.RubPrice, Currency: "RUB", Days: plan.Days, Status: "pending", CreatedAt: time.Now()})
	url := payment.Confirmation.ConfirmationURL
	pageURL := strings.TrimRight(a.cfg.PublicBaseURL, "/") + "/pay?order=" + payment.ID
	text := fmt.Sprintf("Платёж СБП создан.\nТариф: %s\nСумма: %d ₽\nID: %s\n\nПосле оплаты бот пришлёт ссылку активации.", plan.Title, plan.RubPrice, payment.ID)
	rows := [][]InlineKeyboardButton{{{Text: "Оплатить по СБП", URL: url}}}
	if strings.HasPrefix(a.cfg.PublicBaseURL, "http") {
		rows = append(rows, []InlineKeyboardButton{{Text: "Открыть страницу оплаты", URL: pageURL}})
	}
	rows = append(rows, []InlineKeyboardButton{{Text: "Проверить оплату", CallbackData: "check:" + payment.ID}})
	a.bot.SendMessage(chatID, text, &InlineKeyboardMarkup{InlineKeyboard: rows})
}

func (a *App) createSBPCoins(chatID, userID int64, pack CoinPack, accountID string) {
	if !a.cfg.SBPEnabled() || a.yoo == nil {
		a.bot.SendMessage(chatID, "СБП не настроен.", nil)
		return
	}
	orderID := newOrderID("coins")
	returnURL := strings.TrimRight(a.cfg.PublicBaseURL, "/") + "/return?order=" + orderID
	meta := map[string]string{
		"user_id":    strconv.FormatInt(userID, 10),
		"chat_id":    strconv.FormatInt(chatID, 10),
		"kind":       "coins",
		"pack":       pack.Code,
		"coins":      strconv.Itoa(pack.Amount),
		"account_id": accountID,
		"order_id":   orderID,
	}
	payment, err := a.yoo.CreateSBPPayment(pack.RubPrice, fmt.Sprintf("%s для %s", pack.Title, accountID), returnURL, meta)
	if err != nil {
		log.Println("createSBPPayment:", err)
		a.bot.SendMessage(chatID, "Не удалось создать платёж СБП: "+err.Error(), nil)
		return
	}
	_ = a.store.AddOrder(Order{ID: payment.ID, UserID: userID, ChatID: chatID, Product: pack.Code, Title: pack.Title, Method: "sbp", Amount: pack.RubPrice, Currency: "RUB", Coins: pack.Amount, AccountID: accountID, Status: "pending", CreatedAt: time.Now()})
	url := payment.Confirmation.ConfirmationURL
	pageURL := strings.TrimRight(a.cfg.PublicBaseURL, "/") + "/pay?order=" + payment.ID
	text := fmt.Sprintf("Платёж СБП создан.\nПакет: %s\nАккаунт: %s\nСумма: %d ₽\nID: %s", pack.Title, accountID, pack.RubPrice, payment.ID)
	rows := [][]InlineKeyboardButton{{{Text: "Оплатить по СБП", URL: url}}}
	if strings.HasPrefix(a.cfg.PublicBaseURL, "http") {
		rows = append(rows, []InlineKeyboardButton{{Text: "Открыть страницу оплаты", URL: pageURL}})
	}
	rows = append(rows, []InlineKeyboardButton{{Text: "Проверить оплату", CallbackData: "check:" + payment.ID}})
	a.bot.SendMessage(chatID, text, &InlineKeyboardMarkup{InlineKeyboard: rows})
}

func (a *App) handleCheck(chatID, userID int64, text string) {
	parts := strings.Fields(text)
	if len(parts) != 2 {
		a.bot.SendMessage(chatID, "Использование: /check <payment_id>", nil)
		return
	}
	a.checkAndActivate(chatID, userID, parts[1])
}

func (a *App) checkAndActivate(chatID, userID int64, paymentID string) {
	if !a.cfg.SBPEnabled() || a.yoo == nil {
		a.bot.SendMessage(chatID, "СБП не настроен.", nil)
		return
	}
	p, err := a.yoo.GetPayment(paymentID)
	if err != nil {
		log.Println("getPayment:", err)
		a.bot.SendMessage(chatID, "Ошибка проверки платежа: "+err.Error(), nil)
		return
	}
	if p.Status != "succeeded" || !p.Paid {
		a.bot.SendMessage(chatID, "Платёж ещё не подтверждён. Статус: "+p.Status, nil)
		return
	}
	metaUID := p.Metadata["user_id"]
	if metaUID != "" && metaUID != strconv.FormatInt(userID, 10) {
		a.bot.SendMessage(chatID, "Этот платёж принадлежит другому пользователю.", nil)
		return
	}
	a.fulfillYooPayment(chatID, userID, p)
}

func (a *App) fulfillYooPayment(chatID, userID int64, p *YooPayment) {
	if chatID <= 0 {
		chatID = userID
	}
	order, exists := a.store.GetOrder(p.ID)
	if exists && order.Status == "paid" {
		if order.Link != "" {
			a.bot.SendMessage(chatID, "Этот платёж уже подтверждён.\nСсылка активации:\n"+order.Link, nil)
		} else {
			a.bot.SendMessage(chatID, "Этот платёж уже подтверждён.", nil)
		}
		return
	}
	kind := p.Metadata["kind"]
	switch kind {
	case "sub":
		days, _ := strconv.Atoi(p.Metadata["days"])
		if days <= 0 {
			days = 30
		}
		link, err := CreateBushuevActivationLink(days)
		if err != nil {
			a.bot.SendMessage(chatID, "Платёж подтверждён, но не удалось создать ссылку активации.", nil)
			return
		}
		sub, err := a.store.Grant(userID, p.Metadata["plan"], days, link, "")
		if err != nil {
			log.Println("grant:", err)
		}
		_, _, _ = a.store.MarkOrderPaid(p.ID, link)
		msg := fmt.Sprintf("✅ Оплата СБП подтверждена.\nСрок: %d дней\nПодписка активна до: %s\n\nСсылка активации (откройте в приложении Bushuev Proxy):\n%s", days, sub.ActiveTo.Format("02.01.2006 15:04 MST"), link)
		a.bot.SendMessage(chatID, msg, nil)
	case "coins":
		coins, _ := strconv.Atoi(p.Metadata["coins"])
		accountID := p.Metadata["account_id"]
		_, _, _ = a.store.MarkOrderPaid(p.ID, "")
		msg := fmt.Sprintf("✅ Оплата СБП подтверждена.\nПакет: %d коинов\nID аккаунта: %s\n\nЗаявка на зачисление принята. Сохраните этот ID для подтверждения.", coins, accountID)
		a.bot.SendMessage(chatID, msg, nil)
	default:
		// fallback: treat as subscription
		days := 30
		link, err := CreateBushuevActivationLink(days)
		if err != nil {
			a.bot.SendMessage(chatID, "Платёж подтверждён, но не удалось создать ссылку.", nil)
			return
		}
		sub, _ := a.store.Grant(userID, "sbp", days, link, "")
		_, _, _ = a.store.MarkOrderPaid(p.ID, link)
		a.bot.SendMessage(chatID, fmt.Sprintf("✅ Оплата подтверждена. Подписка до %s\nСсылка:\n%s", sub.ActiveTo.Format("02.01.2006 15:04 MST"), link), nil)
	}
}

func (a *App) startHTTP() {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	})
	mux.HandleFunc("/", a.handlePayPage)
	mux.HandleFunc("/pay", a.handlePayPage)
	mux.HandleFunc("/api/create_sbp_payment", a.handleCreateSBPPayment)
	mux.HandleFunc("/api/payment_status", a.handlePaymentStatus)
	mux.HandleFunc("/return", a.handleReturn)
	mux.HandleFunc("/yookassa/webhook", a.handleYooWebhook)
	server := &http.Server{Addr: a.cfg.ListenAddr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	log.Println("HTTP сервер слушает", a.cfg.ListenAddr)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Println("http server:", err)
	}
}

type yooWebhook struct {
	Event  string     `json:"event"`
	Object YooPayment `json:"object"`
}

func (a *App) handleYooWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var wh yooWebhook
	if err := json.NewDecoder(r.Body).Decode(&wh); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if wh.Object.ID == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	p, err := a.yoo.GetPayment(wh.Object.ID)
	if err != nil {
		log.Println("webhook getPayment:", err)
		w.WriteHeader(http.StatusOK)
		return
	}
	if p.Status == "succeeded" && p.Paid {
		uid, err1 := strconv.ParseInt(p.Metadata["user_id"], 10, 64)
		chatID, err2 := strconv.ParseInt(p.Metadata["chat_id"], 10, 64)
		if err1 != nil {
			w.WriteHeader(http.StatusOK)
			return
		}
		if err2 != nil {
			chatID = uid
		}
		if chatID <= 0 {
			chatID = uid
		}
		a.fulfillYooPayment(chatID, uid, p)
	}
	w.WriteHeader(http.StatusOK)
	w.Write([]byte("ok"))
}

func (a *App) handlePayPage(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" && r.URL.Path != "/pay" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, payPageHTML(a.cfg))
}

func payPageHTML(cfg Config) string {
	sbpDisabled := ""
	if !cfg.SBPEnabled() {
		sbpDisabled = "disabled"
	}
	options := ""
	for _, p := range cfg.SBPPlans {
		options += fmt.Sprintf(`<option value="%s">%s — %d ₽ (%d дней)</option>`, p.Code, p.Title, p.RubPrice, p.Days)
	}
	for _, p := range cfg.CoinPacks {
		options += fmt.Sprintf(`<option value="%s">%s — %d ₽ (для аккаунта)</option>`, p.Code, p.Title, p.RubPrice)
	}
	_ = sbpDisabled
	return `<!doctype html>
<html lang="ru">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Bushuev Proxy — оплата</title>
  <style>
    :root{--bg:#070b21;--bg2:#1a1242;--card:#151d3dcc;--line:#5d86ff55;--text:#f7f9ff;--muted:#aab6dd;--cyan:#00e5ff;--green:#2cffb8;--mag:#ff5ce1}
    *{box-sizing:border-box} body{margin:0;min-height:100vh;font-family:system-ui,-apple-system,Segoe UI,Roboto,sans-serif;color:var(--text);background:radial-gradient(900px 500px at 10% -10%,#7b3dff55,transparent),radial-gradient(700px 500px at 100% 10%,#00aaff44,transparent),linear-gradient(180deg,var(--bg),#0c1433 50%,#081021);padding:20px}
    .wrap{max-width:760px;margin:0 auto}
    .hero{padding:28px 10px 10px;text-align:center}
    .badge{display:inline-block;padding:8px 14px;border:1px solid #ffffff33;border-radius:999px;color:var(--cyan);font-size:12px;letter-spacing:.12em;margin-bottom:14px;background:#ffffff10}
    h1{margin:0;font-size:40px;line-height:1;letter-spacing:.02em} h1 span{color:#a8c8ff}
    .sub{color:var(--muted);margin:14px auto 0;max-width:560px;line-height:1.5}
    .grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(220px,1fr));gap:14px;margin:26px 0}
    .plan{background:linear-gradient(180deg,#ffffff18,#ffffff08);border:1px solid var(--line);border-radius:20px;padding:18px;box-shadow:0 10px 30px #00000035}
    .plan.hot{border-color:#ff7adf88;box-shadow:0 0 0 1px #ff7adf44,0 16px 40px #7a2cff33}
    .tag{font-size:11px;color:var(--cyan);font-weight:700;letter-spacing:.1em}
    .name{font-size:24px;font-weight:800;margin:10px 0 4px}
    .price{font-size:34px;font-weight:800;margin:8px 0}.price small{font-size:15px;color:var(--muted);font-weight:600}
    .muted{color:var(--muted);font-size:14px;line-height:1.5}
    .card{background:linear-gradient(180deg,#18214bcc,#101736dd);border:1px solid var(--line);border-radius:24px;padding:22px;margin-top:18px}
    label{display:block;margin:14px 0 6px;color:var(--muted);font-size:14px}
    input,select{width:100%;padding:14px;border-radius:14px;border:1px solid #6f8dff55;background:#0b122a;color:var(--text);font-size:16px}
    button{margin-top:18px;width:100%;padding:16px;border:0;border-radius:16px;font-size:17px;font-weight:800;cursor:pointer;color:#07131a;background:linear-gradient(90deg,var(--green),#43d7ff)}
    button:disabled{opacity:.5;cursor:not-allowed}
    .status{margin-top:16px;padding:14px;border-radius:14px;background:#081126;border:1px solid #4a6bc955;white-space:pre-wrap;line-height:1.5}
    a{color:#8de8ff} .foot{margin-top:18px;color:var(--muted);font-size:13px;text-align:center;line-height:1.5}
    .coins{color:#ffe066}
  </style>
</head>
<body>
  <div class="wrap">
    <div class="hero">
      <div class="badge">BUSHUEV PROXY</div>
      <h1>Подписка <span>VPN</span></h1>
      <p class="sub">Оплата СБП. После подтверждения вы получите ссылку активации — откройте её в приложении Bushuev Proxy.</p>
    </div>
    <div class="note" style="margin-bottom:18px">Тарифы СБП: 2 месяца — 50 ₽, 4 месяца — 100 ₽, 1 год — 225 ₽. Тарифы за звёзды в Telegram-боте: 2 месяца — 50 ⭐, 6 месяцев — 100 ⭐, 1 год — 150 ⭐.</div>
    <div class="grid">
      ` + func() string {
		cards := ""
		tags := []string{"СТАРТ", "ПОПУЛЯРНЫЙ", "МАКСИМУМ"}
		muts := []string{"Быстрый старт.", "Выгодный выбор.", "Максимальная выгода."}
		for i, p := range cfg.SBPPlans {
			cls := "plan"
			if i == 1 {
				cls = "plan hot"
			}
			tag := "ТАРИФ"
			if i < len(tags) {
				tag = tags[i]
			}
			mut := ""
			if i < len(muts) {
				mut = muts[i]
			}
			name := fmt.Sprintf("%d дней", p.Days)
			if p.Days == 60 {
				name = "2 месяца"
			}
			if p.Days == 120 {
				name = "4 месяца"
			}
			if p.Days == 180 {
				name = "6 месяцев"
			}
			if p.Days == 365 {
				name = "1 год"
			}
			cards += fmt.Sprintf("<div class=\"%s\"><div class=\"tag\">%s</div><div class=\"name\">%s</div><div class=\"price\">%d <small>₽</small></div><div class=\"muted\">%s</div></div>", cls, tag, name, p.RubPrice, mut)
		}
		return cards
	}() + `
    </div>
    <div class="card">
      <div style="font-size:22px;font-weight:800">Оплатить СБП</div>
      <p class="muted" style="margin:8px 0 0">Для подписки ссылка активации придёт сразу после оплаты. Для коинов укажите ID аккаунта из приложения.</p>
      <label for="product">Что купить</label>
      <select id="product">` + options + `</select>
      <label for="uid">Ваш Telegram ID (необязательно, для статуса в боте)</label>
      <input id="uid" type="number" placeholder="Например 123456789" min="0">
      <label for="account">ID аккаунта в приложении (обязательно для коинов)</label>
      <input id="account" type="text" placeholder="Логин / имя / ID в Bushuev Proxy" maxlength="64">
      <p class="muted" style="margin:8px 0 0;font-size:13px">Для покупки коинов укажите ID аккаунта из приложения — он будет привязан к заказу.</p>
      <button id="payBtn" ` + sbpDisabled + `>Создать ссылку на оплату</button>
      <div id="status" class="status">` + func() string {
		if cfg.SBPEnabled() {
			return "Готово к оплате."
		}
		return "СБП не настроен на сервере."
	}() + `</div>
    </div>
    <div class="foot">После оплаты подписки вы получите ссылку вида <span style="color:#c7d7ff">bushuevproxy://activate?...</span> — откройте её на телефоне с установленным Bushuev Proxy. Для оплаты Telegram Stars используйте бота.</div>
  </div>
<script>
const statusEl=document.getElementById('status');
const uidEl=document.getElementById('uid');
const productEl=document.getElementById('product');
const accountEl=document.getElementById('account');
const payBtn=document.getElementById('payBtn');
const params=new URLSearchParams(location.search);
if(params.get('uid')) uidEl.value=params.get('uid');
if(params.get('order')) poll(params.get('order'), params.get('uid')||'0');
async function poll(orderId,uid){
  statusEl.textContent='Ожидаем подтверждение оплаты...\nID: '+orderId;
  const timer=setInterval(async()=>{
    try{
      const r=await fetch('/api/payment_status?payment_id='+encodeURIComponent(orderId)+'&uid='+encodeURIComponent(uid));
      const d=await r.json();
      if(d.active && d.link){
        clearInterval(timer);
        statusEl.innerHTML='Оплата подтверждена. Подписка активна до: '+d.active_to+'\n\nСсылка активации (откройте в приложении):\n<a href="'+d.link+'">'+d.link+'</a>';
      } else if(d.active){
        clearInterval(timer);
        statusEl.textContent='Оплата подтверждена. '+(d.message||'');
      } else {
        statusEl.textContent='Ожидаем оплату...\nСтатус: '+(d.status||'pending')+'\nID: '+orderId;
      }
    }catch(e){ statusEl.textContent='Проверка статуса... ('+e.message+')'; }
  },4000);
}
payBtn && payBtn.addEventListener('click', async ()=>{
  const uid=uidEl.value.trim()||'0';
  const product=productEl.value;
  const account=accountEl.value.trim();
  if(product.startsWith('coins_') && !account){ statusEl.textContent='Для покупки коинов укажите ID аккаунта в приложении.'; return; }
  payBtn.disabled=true; statusEl.textContent='Создаём платёж...';
  try{
    const r=await fetch('/api/create_sbp_payment',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({uid:Number(uid),product,account_id:account})});
    const d=await r.json();
    if(!r.ok||d.error) throw new Error(d.error||('HTTP '+r.status));
    statusEl.innerHTML='Ссылка на оплату создана: <a href="'+d.confirmation_url+'" target="_blank" rel="noopener">оплатить в СБП</a>\nID: '+d.payment_id;
    window.open(d.confirmation_url,'_blank');
    poll(d.payment_id, uid);
  }catch(e){ statusEl.textContent='Ошибка: '+e.message; payBtn.disabled=false; }
});
</script>
</body>
</html>`
}

func (a *App) handleCreateSBPPayment(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		json.NewEncoder(w).Encode(map[string]any{"error": "method not allowed"})
		return
	}
	if !a.cfg.SBPEnabled() || a.yoo == nil {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{"error": "SBP не настроен"})
		return
	}
	var req struct {
		UID       int64  `json:"uid"`
		Product   string `json:"product"`
		AccountID string `json:"account_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{"error": "bad json"})
		return
	}
	// UID может быть 0 для покупки через веб-страницу (ссылка покажется на странице).
	if req.UID < 0 {
		req.UID = 0
	}
	product := req.Product
	if product == "" {
		if len(a.cfg.SBPPlans) > 0 {
			product = a.cfg.SBPPlans[0].Code
		}
	}
	meta := map[string]string{"user_id": strconv.FormatInt(req.UID, 10), "chat_id": strconv.FormatInt(req.UID, 10)}
	var amount int
	var desc string
	var order Order
	if plan, ok := a.cfg.PlanByCode(product); ok {
		isSBP := strings.HasPrefix(plan.Code, "sbp_")
		if !isSBP {
			// map stars-plan to SBP plan by days
			for _, sp := range a.cfg.SBPPlans {
				if sp.Days == plan.Days {
					plan = sp
					isSBP = true
					break
				}
			}
		}
		if !isSBP && plan.RubPrice == 0 {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]any{"error": "этот тариф доступен только за звёзды в Telegram"})
			return
		}
		amount = plan.RubPrice
		desc = fmt.Sprintf("%s на %d дней", plan.Title, plan.Days)
		meta["kind"] = "sub"
		meta["plan"] = plan.Code
		meta["days"] = strconv.Itoa(plan.Days)
		order = Order{UserID: req.UID, ChatID: req.UID, Product: plan.Code, Title: plan.Title, Method: "sbp", Amount: amount, Currency: "RUB", Days: plan.Days, Status: "pending", CreatedAt: time.Now()}
	} else if pack, ok := a.cfg.CoinByCode(product); ok {
		accountID := strings.TrimSpace(req.AccountID)
		if accountID == "" {
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]any{"error": "для коинов нужен ID аккаунта"})
			return
		}
		amount = pack.RubPrice
		desc = fmt.Sprintf("%s для %s", pack.Title, accountID)
		meta["kind"] = "coins"
		meta["pack"] = pack.Code
		meta["coins"] = strconv.Itoa(pack.Amount)
		meta["account_id"] = accountID
		order = Order{UserID: req.UID, ChatID: req.UID, Product: pack.Code, Title: pack.Title, Method: "sbp", Amount: amount, Currency: "RUB", Coins: pack.Amount, AccountID: accountID, Status: "pending", CreatedAt: time.Now()}
	} else {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{"error": "неизвестный товар"})
		return
	}
	returnURL := strings.TrimRight(a.cfg.PublicBaseURL, "/") + "/return?uid=" + strconv.FormatInt(req.UID, 10)
	payment, err := a.yoo.CreateSBPPayment(amount, desc, returnURL, meta)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
		return
	}
	order.ID = payment.ID
	_ = a.store.AddOrder(order)
	json.NewEncoder(w).Encode(map[string]any{
		"payment_id":       payment.ID,
		"confirmation_url": payment.Confirmation.ConfirmationURL,
		"status":           payment.Status,
	})
}

func (a *App) handlePaymentStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if !a.cfg.SBPEnabled() || a.yoo == nil {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{"error": "SBP не настроен"})
		return
	}
	paymentID := r.URL.Query().Get("payment_id")
	uidStr := r.URL.Query().Get("uid")
	uid, _ := strconv.ParseInt(uidStr, 10, 64)
	if paymentID == "" {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{"error": "нужен payment_id"})
		return
	}
	p, err := a.yoo.GetPayment(paymentID)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
		return
	}
	resp := map[string]any{"status": p.Status, "paid": p.Paid, "active": false}
	if p.Status == "succeeded" && p.Paid {
		metaUID := p.Metadata["user_id"]
		if metaUID == "" || metaUID == "0" || uidStr == "0" || metaUID == uidStr {
			kind := p.Metadata["kind"]
			if kind == "coins" {
				_, _, _ = a.store.MarkOrderPaid(p.ID, "")
				resp["active"] = true
				resp["message"] = fmt.Sprintf("Оплата подтверждена. Пакет: %s коинов. ID аккаунта: %s. Заявка принята.", p.Metadata["coins"], p.Metadata["account_id"])
			} else {
				days, _ := strconv.Atoi(p.Metadata["days"])
				if days <= 0 {
					days = 30
				}
				link, err := CreateBushuevActivationLink(days)
				if err == nil {
					sub, err2 := a.store.Grant(uid, p.Metadata["plan"], days, link, "")
					if err2 == nil {
						resp["active"] = true
						resp["active_to"] = sub.ActiveTo.Format("02.01.2006 15:04 MST")
						resp["link"] = link
						_, _, _ = a.store.MarkOrderPaid(p.ID, link)
						chatID, _ := strconv.ParseInt(p.Metadata["chat_id"], 10, 64)
						if chatID > 0 {
							_ = a.bot.SendMessage(chatID, fmt.Sprintf("✅ Оплата СБП подтверждена. Подписка до %s\nСсылка активации:\n%s", sub.ActiveTo.Format("02.01.2006 15:04 MST"), link), nil)
						}
					}
				}
			}
		} else {
			resp["error"] = "платёж принадлежит другому пользователю"
		}
	}
	json.NewEncoder(w).Encode(resp)
}

func (a *App) handleReturn(w http.ResponseWriter, r *http.Request) {
	uid := r.URL.Query().Get("uid")
	order := r.URL.Query().Get("order")
	target := "/pay"
	if uid != "" {
		target = "/pay?uid=" + url.QueryEscape(uid)
		if order != "" {
			target += "&order=" + url.QueryEscape(order)
		}
	} else if order != "" {
		target = "/pay?order=" + url.QueryEscape(order)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, "<!doctype html><html lang='ru'><head><meta charset='utf-8'><meta name='viewport' content='width=device-width,initial-scale=1'><title>Возврат</title></head><body style='font-family:system-ui;padding:24px;background:#0b1220;color:#eef2ff'><h2>Возврат после оплаты</h2><p>Если оплата прошла, подписка активируется автоматически.</p><p><a style='color:#8de8ff' href='%s'>Проверить статус</a></p></body></html>", target)
}
