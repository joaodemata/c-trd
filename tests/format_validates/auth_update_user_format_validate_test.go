package format_validates_test

import (
	"strings"
	"testing"

	cmm "c_trd/common"
	fv "c_trd/format_validates"
	"c_trd/tests/testutil"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestUpdateMyUserFormatValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		body         map[string]any
		wantNext     bool
		wantTracking string
		wantChatID   *int64
	}{
		{name: "vacio borra los datos", body: map[string]any{}, wantNext: true},
		{name: "con todo", wantNext: true, wantChatID: ptr(int64(123456789)), body: map[string]any{
			"email": "jmata@example.com", "name": "Joao", "lastName": "Mata", "telegramChatId": 123456789,
		}},
		{name: "chat_id de grupo negativo", body: map[string]any{"telegramChatId": -1001234567890}, wantNext: true, wantChatID: ptr(int64(-1001234567890))},
		{name: "chat_id como texto", body: map[string]any{"telegramChatId": "987654321"}, wantNext: true, wantChatID: ptr(int64(987654321))},
		{name: "chat_id en null", body: map[string]any{"telegramChatId": nil}, wantNext: true},
		{name: "chat_id en cero", body: map[string]any{"telegramChatId": 0}, wantTracking: "CC003"},
		// El texto que no es numero falla al leer el body, antes del validador
		{name: "chat_id que no es numero", body: map[string]any{"telegramChatId": "@jmata"}, wantTracking: "CC001"},
		{name: "email invalido", body: map[string]any{"email": "no-es-email"}, wantTracking: "CC003"},
		{name: "nombre vacio", body: map[string]any{"name": ""}, wantTracking: "CC003"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			spy := runAuthFormatValidate(t, fv.UpdateMyUserFormatValidate, tt.body, tt.wantNext, tt.wantTracking)
			if !tt.wantNext {
				return
			}

			payload, errCtx := cmm.GetFromRequestContext[*fv.UpdateMyUserFormat](spy.Request, "payload")
			testutil.RequireEmptyError(t, errCtx)
			if (tt.wantChatID == nil) != (payload.TelegramChatId == nil) {
				t.Fatalf("telegramChatId = %v, se esperaba %v", payload.TelegramChatId, tt.wantChatID)
			}
			if tt.wantChatID != nil && *payload.TelegramChatId != *tt.wantChatID {
				t.Errorf("telegramChatId = %d, se esperaba %d", *payload.TelegramChatId, *tt.wantChatID)
			}
		})
	}
}

func validUpdateUserBody() map[string]any {
	return map[string]any{
		"idUser":          primitive.NewObjectID().Hex(),
		"username":        "jmata",
		"idTypePrivilege": cmm.UserPrivilegeGenericUser.ID.Hex(),
		"isActive":        true,
	}
}

func TestUpdateUserFormatValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		edit         func(body map[string]any)
		wantNext     bool
		wantTracking string
	}{
		{name: "solo los obligatorios", edit: func(map[string]any) {}, wantNext: true},
		{name: "con todos los opcionales", wantNext: true, edit: func(b map[string]any) {
			b["email"] = "jmata@example.com"
			b["name"] = "Joao"
			b["lastName"] = "Mata"
			b["telegramChatId"] = 123456789
			b["maxTriggersQuantity"] = 10
			b["maxConditionsQuantity"] = 0
			b["availableApis"] = []string{primitive.NewObjectID().Hex(), primitive.NewObjectID().Hex()}
		}},
		{name: "desactivar", edit: func(b map[string]any) { b["isActive"] = false }, wantNext: true},
		{name: "limites en null", edit: func(b map[string]any) { b["maxTriggersQuantity"] = nil }, wantNext: true},
		{name: "sin usuario", edit: func(b map[string]any) { delete(b, "idUser") }, wantTracking: "CC003"},
		{name: "usuario que no es ObjectID", edit: func(b map[string]any) { b["idUser"] = "abc" }, wantTracking: "CC003"},
		{name: "sin isActive", edit: func(b map[string]any) { delete(b, "isActive") }, wantTracking: "CC003"},
		{name: "sin privilegio", edit: func(b map[string]any) { delete(b, "idTypePrivilege") }, wantTracking: "CC003"},
		{name: "sin username", edit: func(b map[string]any) { delete(b, "username") }, wantTracking: "CC003"},
		{name: "username con mayusculas", edit: func(b map[string]any) { b["username"] = "JMata" }, wantTracking: "CC003"},
		{name: "username largo", edit: func(b map[string]any) { b["username"] = strings.Repeat("a", 33) }, wantTracking: "CC003"},
		{name: "limite negativo", edit: func(b map[string]any) { b["maxConditionsQuantity"] = -1 }, wantTracking: "CC003"},
		{name: "api que no es ObjectID", edit: func(b map[string]any) { b["availableApis"] = []string{"API-X"} }, wantTracking: "CC003"},
		{name: "apis repetidas", edit: func(b map[string]any) {
			id := primitive.NewObjectID().Hex()
			b["availableApis"] = []string{id, id}
		}, wantTracking: "CC003"},
		{name: "chat_id en cero", edit: func(b map[string]any) { b["telegramChatId"] = 0 }, wantTracking: "CC003"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			body := validUpdateUserBody()
			tt.edit(body)

			spy := runAuthFormatValidate(t, fv.UpdateUserFormatValidate, body, tt.wantNext, tt.wantTracking)
			if !tt.wantNext {
				return
			}

			payload, errCtx := cmm.GetFromRequestContext[*fv.UpdateUserFormat](spy.Request, "payload")
			testutil.RequireEmptyError(t, errCtx)
			if payload.IsActive == nil || *payload.IsActive != body["isActive"] {
				t.Errorf("isActive = %v, se esperaba %v", payload.IsActive, body["isActive"])
			}
		})
	}
}

func ptr[T any](value T) *T {
	return &value
}
