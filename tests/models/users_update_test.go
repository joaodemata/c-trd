package models_test

import (
	"encoding/json"
	"testing"
	"time"

	cmm "c_trd/common"
	"c_trd/models"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestUserConfig_JSONIsCamelCase(t *testing.T) {
	t.Parallel()

	chatID := int64(-100123)
	keys := jsonKeys(t, models.UserConfig{TelegramChatID: &chatID})

	requireHiddenKeys(t, keys, []string{"telegram_chat_id", "TelegramChatID"}, []string{"telegramChatId"})
	if string(keys["telegramChatId"]) != "-100123" {
		t.Errorf("telegramChatId = %s, se esperaba -100123", keys["telegramChatId"])
	}
}

func TestNewUserUpdateSet_ProfileOnly(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	email := "jmata@example.com"
	chatID := int64(12345)

	set := models.NewUserUpdateSet(models.UserProfileData{Email: &email, TelegramChatID: &chatID}, nil, now)

	if *set["email"].(*string) != email || *set["config.telegram_chat_id"].(*int64) != chatID {
		t.Errorf("perfil = %v", set)
	}
	// null borra el dato
	if set["name"].(*string) != nil || set["last_name"].(*string) != nil {
		t.Errorf("name y last_name deben quedar null: %v", set)
	}
	if !set["last_updated_at"].(time.Time).Equal(now) {
		t.Errorf("last_updated_at = %v", set["last_updated_at"])
	}
	// El dueño no toca los datos de acceso
	for _, key := range []string{"username", "id_type_privilege", "is_active", "max_triggers_quantity", "available_apis"} {
		if _, ok := set[key]; ok {
			t.Errorf("la llave %q no debe actualizarse sin datos de acceso", key)
		}
	}
	// Solo se reemplaza el chat_id, no el objeto config completo
	if _, ok := set["config"]; ok {
		t.Error("no se debe reemplazar config completo")
	}
}

func TestNewUserUpdateSet_WithAccess(t *testing.T) {
	t.Parallel()

	access := &models.UserAccessData{
		Username:  "jmata",
		Privilege: models.CatalogsModelType{ID: cmm.UserPrivilegeAgent.ID, Tag: cmm.UserPrivilegeAgent.Tag, Name: "Agente", Description: "desc"},
		IsActive:  false,
	}

	set := models.NewUserUpdateSet(models.UserProfileData{}, access, time.Now().UTC())

	if set["username"] != "jmata" || set["id_type_privilege"] != cmm.UserPrivilegeAgent.ID || set["tag_privilege"] != cmm.UserPrivilegeAgent.Tag {
		t.Errorf("acceso = %v", set)
	}
	if set["name_privilege"] != "Agente" || set["description_privilege"] != "desc" || set["is_active"] != false {
		t.Errorf("privilegio copiado = %v", set)
	}
	if set["max_triggers_quantity"].(*int) != nil || set["max_conditions_quantity"].(*int) != nil {
		t.Error("los maximos en null deben quedar sin limite")
	}
	apis, ok := set["available_apis"].([]primitive.ObjectID)
	if !ok || apis == nil || len(apis) != 0 {
		t.Errorf("available_apis = %v, se esperaba []", set["available_apis"])
	}
}

func TestUserSessionDataChanged(t *testing.T) {
	t.Parallel()

	user := models.UsersModelType{Username: "jmata", IDTypePrivilege: cmm.UserPrivilegeGenericUser.ID, IsActive: true}
	same := models.UserAccessData{Username: "jmata", Privilege: models.CatalogsModelType{ID: cmm.UserPrivilegeGenericUser.ID}, IsActive: true}

	tests := []struct {
		name   string
		user   models.UsersModelType
		access func(models.UserAccessData) models.UserAccessData
		want   bool
	}{
		{name: "sin cambios", user: user, access: func(a models.UserAccessData) models.UserAccessData { return a }, want: false},
		{name: "cambia username", user: user, access: func(a models.UserAccessData) models.UserAccessData { a.Username = "otro"; return a }, want: true},
		{name: "cambia privilegio", user: user, access: func(a models.UserAccessData) models.UserAccessData {
			a.Privilege = models.CatalogsModelType{ID: cmm.UserPrivilegeAgent.ID}
			return a
		}, want: true},
		{name: "se desactiva", user: user, access: func(a models.UserAccessData) models.UserAccessData { a.IsActive = false; return a }, want: true},
		{name: "se activa", user: models.UsersModelType{Username: "jmata", IDTypePrivilege: cmm.UserPrivilegeGenericUser.ID, IsActive: false},
			access: func(a models.UserAccessData) models.UserAccessData { return a }, want: false},
		{name: "solo cambian los limites", user: user, access: func(a models.UserAccessData) models.UserAccessData {
			limit := 5
			a.MaxTriggersQuantity = &limit
			return a
		}, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := models.UserSessionDataChanged(tt.user, tt.access(same)); got != tt.want {
				t.Errorf("UserSessionDataChanged = %v, se esperaba %v", got, tt.want)
			}
		})
	}
}

// El config guardado como {} (usuarios creados antes) debe seguir siendo valido para el frontend
func TestUserConfig_EmptyStillSerializes(t *testing.T) {
	t.Parallel()

	raw, err := json.Marshal(models.UsersModelType{})
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var decoded struct {
		Config map[string]any `json:"config"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if value, ok := decoded.Config["telegramChatId"]; !ok || value != nil {
		t.Errorf("config = %v, se esperaba telegramChatId null", decoded.Config)
	}
}
