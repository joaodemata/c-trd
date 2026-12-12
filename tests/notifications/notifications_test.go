package notifications_test

import (
	"context"
	"strings"
	"testing"
	"time"

	cmm "c_trd/common"
	"c_trd/models"
	"c_trd/notifications"
	"c_trd/tests/testutil"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

func ptrFloat(v float64) *float64 { return &v }
func ptrInt64(v int64) *int64     { return &v }

// newOpportunity oportunidad de prueba con las condiciones en los status dados
func newOpportunity(status cmm.CatalogStatus, conditionStatuses ...cmm.CatalogStatus) models.OpportunitiesModelType {
	opportunity := models.OpportunitiesModelType{
		ID:                   primitive.NewObjectID(),
		Trigger:              "Ruptura de rango",
		Asset:                "BTCUSD",
		Action:               "Compra",
		TagStatus:            status.Tag,
		Status:               status.Name,
		CandlestickTimeframe: "4 horas",
		ExpirationDate:       time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC),
		PriceTriggered:       ptrFloat(97500.5),
		TakeProfit:           []models.RiskManagement{{TargetPrice: 105000}, {TargetPrice: 110000}},
	}
	for i, conditionStatus := range conditionStatuses {
		opportunity.Conditions = append(opportunity.Conditions, models.Condition{
			NameCondition: []string{"RSI bajo 30", "Volumen sobre la media", "Polymarket sobre 60%"}[i],
			TagStatus:     conditionStatus.Tag,
			Status:        conditionStatus.Name,
		})
	}

	return opportunity
}

func TestNewOpportunityNotificationMessage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		opportunity models.OpportunitiesModelType
		contains    []string
		notContains []string
	}{
		{
			name:        "creada con condiciones faltantes muestra el status de cada una",
			opportunity: newOpportunity(cmm.OpportunityStatusOngoing, cmm.GenericStatusActive, cmm.GenericStatusInactive, cmm.GenericStatusInactive),
			contains: []string{
				"🆕 Nueva oportunidad: BTCUSD · Compra",
				"Trigger: Ruptura de rango",
				"Precio de disparo: 97500.5",
				"Expira: 2026-12-05 12:00 UTC",
				"Take profit: 105000, 110000",
				"Condiciones (1/3 cumplidas):",
				"✅ RSI bajo 30",
				"❌ Volumen sobre la media (" + cmm.GenericStatusInactive.Name + ")",
				"❌ Polymarket sobre 60%",
			},
			notContains: []string{"Stop loss"},
		},
		{
			name:        "creada con todas las condiciones cumplidas no muestra condiciones",
			opportunity: newOpportunity(cmm.OpportunityStatusOngoing, cmm.GenericStatusActive, cmm.GenericStatusActive),
			contains:    []string{"🆕 Nueva oportunidad"},
			notContains: []string{"Condiciones", "✅", "❌"},
		},
		{
			name: "activa muestra el precio de activacion y no las condiciones",
			opportunity: func() models.OpportunitiesModelType {
				o := newOpportunity(cmm.OpportunityStatusActive, cmm.GenericStatusActive)
				o.PriceActiveOportunity = ptrFloat(98000)
				return o
			}(),
			contains:    []string{"🚀 Oportunidad activa: BTCUSD · Compra", "Precio de disparo: 97500.5", "Precio de activacion: 98000"},
			notContains: []string{"Condiciones", "✅"},
		},
		{
			name:        "activa sin precio de activacion no lo muestra",
			opportunity: newOpportunity(cmm.OpportunityStatusActive),
			contains:    []string{"🚀 Oportunidad activa"},
			notContains: []string{"Precio de activacion"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			notification, err := notifications.NewOpportunityNotification(tt.opportunity, models.UsersModelType{ID: primitive.NewObjectID()})
			testutil.RequireEmptyError(t, err)

			for _, want := range tt.contains {
				if !strings.Contains(notification.Message, want) {
					t.Errorf("message no contiene %q:\n%s", want, notification.Message)
				}
			}
			for _, unwanted := range tt.notContains {
				if strings.Contains(notification.Message, unwanted) {
					t.Errorf("message contiene %q:\n%s", unwanted, notification.Message)
				}
			}
		})
	}
}

func TestNewOpportunityNotificationChannel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		chatID          *int64
		wantType        cmm.CatalogStatus
		wantStatus      cmm.CatalogStatus
		wantDestination string
	}{
		{name: "con chat_id va por telegram y queda pendiente", chatID: ptrInt64(-100123), wantType: cmm.NotificationTypeOpportunity, wantStatus: cmm.NotificationStatusPending, wantDestination: "-100123"},
		{name: "sin chat_id va al frontend y nace enviada", chatID: nil, wantType: cmm.NotificationTypeFrontend, wantStatus: cmm.NotificationStatusSent, wantDestination: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			owner := models.UsersModelType{ID: primitive.NewObjectID(), Config: models.UserConfig{TelegramChatID: tt.chatID}}
			opportunity := newOpportunity(cmm.OpportunityStatusOngoing, cmm.GenericStatusInactive)

			notification, err := notifications.NewOpportunityNotification(opportunity, owner)
			testutil.RequireEmptyError(t, err)

			if notification.TagTypeNotification != tt.wantType.Tag {
				t.Errorf("type = %s, want %s", notification.TagTypeNotification, tt.wantType.Tag)
			}
			if notification.TagStatus != tt.wantStatus.Tag {
				t.Errorf("status = %s, want %s", notification.TagStatus, tt.wantStatus.Tag)
			}
			if notification.Destination != tt.wantDestination {
				t.Errorf("destination = %q, want %q", notification.Destination, tt.wantDestination)
			}
			if notification.IDUser != owner.ID {
				t.Errorf("idUser = %s, want %s", notification.IDUser.Hex(), owner.ID.Hex())
			}
			wantDedup := opportunity.ID.Hex() + ":" + cmm.OpportunityStatusOngoing.Tag
			if notification.DedupKey != wantDedup {
				t.Errorf("dedupKey = %q, want %q", notification.DedupKey, wantDedup)
			}
		})
	}
}

func TestNewOpportunityNotificationStatusNotNotified(t *testing.T) {
	t.Parallel()

	for _, status := range []cmm.CatalogStatus{cmm.OpportunityStatusExpired, cmm.OpportunityStatusFinished, cmm.OpportunityStatusCanceled} {
		t.Run(status.Tag, func(t *testing.T) {
			t.Parallel()

			_, err := notifications.NewOpportunityNotification(newOpportunity(status), models.UsersModelType{ID: primitive.NewObjectID()})
			testutil.RequireTrackingCode(t, err, "NNOTE001")
		})
	}
}

func TestNewOpportunityNotificationTruncatesLongMessage(t *testing.T) {
	t.Parallel()

	opportunity := newOpportunity(cmm.OpportunityStatusActive)
	opportunity.Trigger = strings.Repeat("ñ", cmm.TelegramMaxMessageLength*2)

	notification, err := notifications.NewOpportunityNotification(opportunity, models.UsersModelType{ID: primitive.NewObjectID()})
	testutil.RequireEmptyError(t, err)

	if got := len([]rune(notification.Message)); got != cmm.TelegramMaxMessageLength {
		t.Errorf("largo = %d, want %d", got, cmm.TelegramMaxMessageLength)
	}
}

func TestSendNotificationFrontendIsNotSent(t *testing.T) {
	t.Parallel()

	notification, err := models.NewNotificationModel(cmm.NotificationTypeFrontend, models.NotificationData{
		IDUser:   primitive.NewObjectID(),
		Message:  "hola",
		DedupKey: "frontend:1",
	})
	testutil.RequireEmptyError(t, err)

	_, err = notifications.SendNotification(context.Background(), notification)
	testutil.RequireTrackingCode(t, err, "NNOTE002")
}

func TestNewCompanyMemoNotification(t *testing.T) {
	t.Parallel()

	companyRun := models.AgentCompanyRunsModelType{
		ID:       primitive.NewObjectID(),
		Memo:     "Semana de miedo extremo con la FED en pausa.",
		IDTheses: []primitive.ObjectID{primitive.NewObjectID()},
	}
	withErrors := companyRun
	withErrors.Errors = []string{"TREND_ANALYST sin salida valida tras 3 intentos"}
	long := companyRun
	long.Memo = strings.Repeat("ñ", cmm.TelegramMaxMessageLength)

	tests := []struct {
		name            string
		companyRun      models.AgentCompanyRunsModelType
		chatID          *int64
		wantType        cmm.CatalogStatus
		wantStatus      cmm.CatalogStatus
		wantDestination string
		contains        []string
		notContains     string
	}{
		{"con telegram queda pendiente de envio", companyRun, ptrInt64(987), cmm.NotificationTypeAgentRun, cmm.NotificationStatusPending, "987",
			[]string{"Tesis en cola: 1 · Propuestas por revisar: 0", companyRun.Memo}, "Problemas"},
		{"sin telegram va al frontend", companyRun, nil, cmm.NotificationTypeFrontend, cmm.NotificationStatusSent, "", []string{companyRun.Memo}, "Problemas"},
		{"con errores los cuenta", withErrors, ptrInt64(987), cmm.NotificationTypeAgentRun, cmm.NotificationStatusPending, "987", []string{"Problemas en la corrida: 1"}, "TREND_ANALYST"},
		{"memo largo se corta", long, ptrInt64(987), cmm.NotificationTypeAgentRun, cmm.NotificationStatusPending, "987", []string{"…"}, "Problemas"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			superUser := models.UsersModelType{ID: primitive.NewObjectID()}
			superUser.Config.TelegramChatID = tt.chatID
			notification, err := notifications.NewCompanyMemoNotification(tt.companyRun, superUser)
			testutil.RequireEmptyError(t, err)

			if notification.TagTypeNotification != tt.wantType.Tag || notification.TagStatus != tt.wantStatus.Tag || notification.Destination != tt.wantDestination {
				t.Errorf("tipo = %s, status = %s, destino = %q", notification.TagTypeNotification, notification.TagStatus, notification.Destination)
			}
			if notification.IDUser != superUser.ID || notification.DedupKey != tt.companyRun.ID.Hex()+":COMPANY_MEMO" {
				t.Errorf("usuario = %s, dedupKey = %s", notification.IDUser.Hex(), notification.DedupKey)
			}
			if length := len([]rune(notification.Message)); length > cmm.TelegramMaxMessageLength {
				t.Errorf("el mensaje tiene %d caracteres", length)
			}
			for _, want := range tt.contains {
				if !strings.Contains(notification.Message, want) {
					t.Errorf("message no contiene %q:\n%s", want, notification.Message)
				}
			}
			if strings.Contains(notification.Message, tt.notContains) {
				t.Errorf("message contiene %q:\n%s", tt.notContains, notification.Message)
			}
		})
	}
}
