package notifications_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	cmm "c_trd/common"
	"c_trd/models"
	"c_trd/notifications"
	"c_trd/tests/testutil"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

const testBotToken = "123456:secret-token"

// newTelegramNotification notificacion pendiente de telegram para el chat dado
func newTelegramNotification(t *testing.T, chatID string) models.NotificationsModelType {
	t.Helper()

	notification, err := models.NewNotificationModel(cmm.NotificationTypeOpportunity, models.NotificationData{
		IDUser:      primitive.NewObjectID(),
		Destination: chatID,
		Message:     "🚀 Oportunidad activa",
		DedupKey:    "opp:OPPORTUNITY-ACTIVE",
	})
	testutil.RequireEmptyError(t, err)

	return notification
}

// Los tests de telegram usan t.Setenv (estado global), por eso no corren en paralelo

func TestIsTelegramConfigured(t *testing.T) {
	t.Setenv(cmm.TelegramBotTokenEnv, "  ")
	if notifications.IsTelegramConfigured() {
		t.Error("IsTelegramConfigured = true con token vacio")
	}

	t.Setenv(cmm.TelegramBotTokenEnv, testBotToken)
	if !notifications.IsTelegramConfigured() {
		t.Error("IsTelegramConfigured = false con token")
	}
}

func TestSendNotificationTelegramSuccess(t *testing.T) {
	var gotPath string
	var gotBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":4242}}`))
	}))
	defer server.Close()

	t.Setenv(cmm.TelegramBotTokenEnv, testBotToken)
	t.Setenv(cmm.TelegramAPIURLEnv, server.URL+"/")

	messageID, err := notifications.SendNotification(context.Background(), newTelegramNotification(t, "-100123"))
	testutil.RequireEmptyError(t, err)

	if messageID != "4242" {
		t.Errorf("messageID = %q, want 4242", messageID)
	}
	if want := "/bot" + testBotToken + "/sendMessage"; gotPath != want {
		t.Errorf("path = %q, want %q", gotPath, want)
	}
	if chatID, _ := gotBody["chat_id"].(float64); chatID != -100123 {
		t.Errorf("chat_id = %v, want -100123", gotBody["chat_id"])
	}
	if text, _ := gotBody["text"].(string); text != "🚀 Oportunidad activa" {
		t.Errorf("text = %q", text)
	}
}

func TestSendNotificationTelegramErrors(t *testing.T) {
	tests := []struct {
		name     string
		token    string
		chatID   string
		response string
		down     bool
		wantCode string
	}{
		{name: "sin token", token: "", chatID: "1", wantCode: "NTELE001"},
		{name: "chat_id no numerico", token: testBotToken, chatID: "@canal", wantCode: "NTELE002"},
		{name: "telegram no responde", token: testBotToken, chatID: "1", down: true, wantCode: "NTELE005"},
		{name: "respuesta invalida", token: testBotToken, chatID: "1", response: `<html>`, wantCode: "NTELE007"},
		{name: "telegram rechaza el mensaje", token: testBotToken, chatID: "1", response: `{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`, wantCode: "NTELE008"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(tt.response))
			}))
			if tt.down {
				server.Close()
			} else {
				defer server.Close()
			}

			t.Setenv(cmm.TelegramBotTokenEnv, tt.token)
			t.Setenv(cmm.TelegramAPIURLEnv, server.URL)

			_, err := notifications.SendNotification(context.Background(), newTelegramNotification(t, tt.chatID))
			testutil.RequireTrackingCode(t, err, tt.wantCode)

			// El token va en la URL: nunca debe aparecer en el error que se guarda en la notificacion
			if strings.Contains(err.Error(), "secret-token") {
				t.Errorf("el error contiene el token: %s", err.Error())
			}
		})
	}
}
