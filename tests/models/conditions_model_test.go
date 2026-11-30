package models_test

import (
	"testing"
	"time"

	cmm "c_trd/common"
	"c_trd/models"
	"c_trd/providers"
	"c_trd/tests/testutil"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/bsontype"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// typeCondition catalogo TYPE_CONDITION fijo de las pruebas
var typeCondition = models.ConditionTypeData{ID: primitive.NewObjectID(), Tag: "SENTIMENT", Name: "Sentimiento"}

// newTestCondition crea una condicion con datos fijos, solo varian el intervalo y los parametros del callback
func newTestCondition(intervalSeconds int, parametersCallback map[string]any) (models.ConditionsModelType, *cmm.ErrorHandler) {
	request := providers.HTTPRequestConfig{URL: "https://www.alphavantage.co/query", Method: "GET", QueryData: map[string]string{"symbol": "AAPL"}}

	return models.NewConditionModel(
		"PUT-CALL-AAPL", "Put/Call AAPL", "Ratio alto o bajo",
		primitive.NewObjectID(), "Alpha Vantage",
		typeCondition,
		primitive.NewObjectID(),
		models.ConditionCronjobData{HttpRequest: request, CallbackFunction: "ProcessAlphaVantageData", ParametersCallback: parametersCallback, IntervalSeconds: intervalSeconds},
		testOwner, testVisibility,
	)
}

func TestNewConditionModel(t *testing.T) {
	t.Parallel()

	before := time.Now().UTC()
	condition, err := newTestCondition(3600, map[string]any{"threshold": 60.5})
	testutil.RequireEmptyError(t, err)

	if condition.ID.IsZero() {
		t.Error("el ID debe generarse en el constructor")
	}
	if condition.Tag != "PUT-CALL-AAPL" || condition.Name != "Put/Call AAPL" || condition.Description != "Ratio alto o bajo" {
		t.Errorf("tag = %s, name = %s, description = %s, se esperaban los datos enviados", condition.Tag, condition.Name, condition.Description)
	}
	if condition.IDTypeCondition != typeCondition.ID || condition.TagTypeCondition != typeCondition.Tag || condition.NameTypeCondition != typeCondition.Name {
		t.Errorf("tipo de condicion = %s/%s, se esperaba la copia de %+v", condition.TagTypeCondition, condition.NameTypeCondition, typeCondition)
	}
	if condition.ParametersCallback["threshold"] != 60.5 {
		t.Errorf("parameters_callback = %v, se esperaban los parametros enviados", condition.ParametersCallback)
	}
	// Una condicion nace inactiva, el cronjob la activa cuando se cumple
	if condition.IDStatus != cmm.GenericStatusInactive.ID || condition.TagStatus != cmm.GenericStatusInactive.Tag {
		t.Errorf("status = %s, toda condicion nace en %s", condition.TagStatus, cmm.GenericStatusInactive.Tag)
	}
	// Solo se crean condiciones que evalua el cronjob
	if condition.IsWebhookOnly || condition.IsProcessing || condition.LogicalDelete {
		t.Errorf("condicion = %+v, se esperaba de cronjob, sin lock y sin borrar", condition)
	}
	if condition.HttpRequest.QueryData["symbol"] != "AAPL" || condition.CallbackFunction != "ProcessAlphaVantageData" {
		t.Errorf("http_request = %+v, callback = %s, se esperaban los datos de cronjob", condition.HttpRequest, condition.CallbackFunction)
	}
	if condition.IntervalSeconds == nil || *condition.IntervalSeconds != 3600 {
		t.Errorf("interval_seconds = %v, se esperaba 3600", condition.IntervalSeconds)
	}
	// Se evalua en la siguiente ejecucion del cronjob
	if condition.NextExecutionAt == nil || condition.NextExecutionAt.Before(before) || condition.NextExecutionAt.Location() != time.UTC {
		t.Errorf("next_execution_at = %v, se esperaba ahora en UTC", condition.NextExecutionAt)
	}
	if condition.LastExecutedAt != nil {
		t.Errorf("last_executed_at = %v, una condicion nueva nunca se ha ejecutado", condition.LastExecutedAt)
	}
}

func TestNewConditionModel_EmptyMetadata(t *testing.T) {
	t.Parallel()

	condition, err := newTestCondition(60, nil)
	testutil.RequireEmptyError(t, err)

	// Integridad de la data: metadata y parameters_callback siempre como objeto y last_executed_at en null
	doc, errMarshal := bson.Marshal(condition)
	if errMarshal != nil {
		t.Fatalf("bson.Marshal: %v", errMarshal)
	}
	raw := bson.Raw(doc)
	if got := raw.Lookup("metadata").Type; got != bsontype.EmbeddedDocument {
		t.Errorf("metadata es %v, se esperaba un objeto", got)
	}
	if got := raw.Lookup("parameters_callback").Type; got != bsontype.EmbeddedDocument {
		t.Errorf("parameters_callback es %v, se esperaba un objeto", got)
	}
	if got := raw.Lookup("last_executed_at").Type; got != bsontype.Null {
		t.Errorf("last_executed_at es %v, se esperaba null", got)
	}
}

func TestNewConditionModel_MinInterval(t *testing.T) {
	t.Parallel()

	_, err := newTestCondition(cmm.ConditionMinIntervalSeconds-1, nil)
	testutil.RequireTrackingCode(t, err, "MCONE001")
}

func TestNewConditionModel_AgentPendingForApprove(t *testing.T) {
	t.Parallel()

	request := providers.HTTPRequestConfig{URL: "https://pro-api.coinmarketcap.com/v3/fear-and-greed/latest", Method: "GET"}
	condition, err := models.NewConditionModel(
		"FNG-BELOW-25", "Miedo extremo", "Fear and Greed menor a 25",
		primitive.NewObjectID(), "CoinMarketCap",
		typeCondition,
		primitive.NewObjectID(),
		models.ConditionCronjobData{HttpRequest: request, CallbackFunction: "FearAndGreedBelow", IntervalSeconds: 3600},
		agentOwner, testVisibility,
	)
	testutil.RequireEmptyError(t, err)

	if condition.IDStatus != cmm.GenericStatusPendingForApprove.ID || condition.TagStatus != cmm.GenericStatusPendingForApprove.Tag {
		t.Errorf("status = %s, la condicion de un agente nace pendiente de aprobacion", condition.TagStatus)
	}

	superUser, err := newTestCondition(3600, nil)
	testutil.RequireEmptyError(t, err)
	if superUser.TagStatus != cmm.GenericStatusInactive.Tag {
		t.Errorf("status = %s, la condicion del super usuario nace inactiva", superUser.TagStatus)
	}
}

func TestNewConditionModel_WebhookID(t *testing.T) {
	t.Parallel()

	first, err := newTestCondition(3600, nil)
	testutil.RequireEmptyError(t, err)
	second, err := newTestCondition(3600, nil)
	testutil.RequireEmptyError(t, err)

	if first.IDWebhook.IsZero() {
		t.Fatal("el id_webhook debe generarse en el constructor")
	}
	if first.IDWebhook == first.ID {
		t.Error("el id_webhook no puede ser el _id de la condicion")
	}
	if first.IDWebhook == second.IDWebhook {
		t.Error("cada condicion debe tener su propio id_webhook")
	}
}

func TestNewWebhookConditionModel(t *testing.T) {
	t.Parallel()

	condition, err := models.NewWebhookConditionModel("RSI-BTC-4H", "RSI BTC 4H", "RSI sobrevendido en TradingView", typeCondition, 14400, nil, testOwner, testVisibility)
	testutil.RequireEmptyError(t, err)

	if !condition.IsWebhookOnly || condition.IDWebhook.IsZero() || condition.IDWebhook == condition.ID {
		t.Errorf("is_webhook_only = %v, id_webhook = %s, se esperaba de webhook con id propio", condition.IsWebhookOnly, condition.IDWebhook.Hex())
	}
	if condition.Tag != "RSI-BTC-4H" || condition.IDTypeCondition != typeCondition.ID || condition.TagTypeCondition != typeCondition.Tag {
		t.Errorf("condicion = %+v, se esperaban los datos enviados", condition)
	}
	if condition.TagStatus != cmm.GenericStatusInactive.Tag {
		t.Errorf("status = %s, se esperaba %s", condition.TagStatus, cmm.GenericStatusInactive.Tag)
	}
	if condition.IntervalSeconds == nil || *condition.IntervalSeconds != 14400 {
		t.Errorf("interval_seconds = %v, se esperaba 14400", condition.IntervalSeconds)
	}
	// Sin vencimiento hasta la primera llamada del hook, y sin datos de cronjob
	if condition.NextExecutionAt != nil || condition.LastExecutedAt != nil {
		t.Errorf("next_execution_at = %v, last_executed_at = %v, se esperaban null", condition.NextExecutionAt, condition.LastExecutedAt)
	}
	if !condition.IDProvider.IsZero() || !condition.IDApi.IsZero() || condition.CallbackFunction != "" || condition.HttpRequest.URL != "" {
		t.Errorf("condicion = %+v, una condicion de webhook no tiene proveedor, API ni callback", condition)
	}
	if condition.Metadata == nil || condition.ParametersCallback == nil {
		t.Error("metadata y parameters_callback deben ser objetos vacios")
	}
	if condition.PineCode != nil {
		t.Errorf("pine_code = %q, sin codigo se esperaba null", *condition.PineCode)
	}
}

// TestNewWebhookConditionModel_PineCode el placeholder {{ID_WEBHOOK}} del codigo se reemplaza por el id_webhook de la condicion
func TestNewWebhookConditionModel_PineCode(t *testing.T) {
	t.Parallel()

	code := `alert('{"idWebhook":"` + cmm.CodeWebhookPlaceholder + `"}', alert.freq_once_per_bar_close)`
	condition, err := models.NewWebhookConditionModel("RSI-BTC-4H", "RSI BTC 4H", "RSI", typeCondition, 14400, &code, testOwner, testVisibility)
	testutil.RequireEmptyError(t, err)

	want := `alert('{"idWebhook":"` + condition.IDWebhook.Hex() + `"}', alert.freq_once_per_bar_close)`
	if condition.PineCode == nil || *condition.PineCode != want {
		t.Errorf("pine_code = %v, se esperaba %q", condition.PineCode, want)
	}
}

// TestNewConditionModel_NoPineCode una condicion de cronjob no tiene codigo
func TestNewConditionModel_NoPineCode(t *testing.T) {
	t.Parallel()

	condition, err := newTestCondition(3600, nil)
	testutil.RequireEmptyError(t, err)

	if condition.PineCode != nil {
		t.Errorf("pine_code = %q, una condicion de cronjob no tiene codigo", *condition.PineCode)
	}
}

func TestNewWebhookConditionModel_MinInterval(t *testing.T) {
	t.Parallel()

	_, err := models.NewWebhookConditionModel("RSI-BTC-4H", "RSI BTC 4H", "RSI", typeCondition, cmm.ConditionMinIntervalSeconds-1, nil, testOwner, testVisibility)
	testutil.RequireTrackingCode(t, err, "MCONE002")
}

func TestNewWebhookConditionModel_AgentPendingForApprove(t *testing.T) {
	t.Parallel()

	condition, err := models.NewWebhookConditionModel("RSI-BTC-4H", "RSI BTC 4H", "RSI", typeCondition, 3600, nil, agentOwner, testVisibility)
	testutil.RequireEmptyError(t, err)

	if condition.TagStatus != cmm.GenericStatusPendingForApprove.Tag {
		t.Errorf("status = %s, la condicion de un agente nace en %s", condition.TagStatus, cmm.GenericStatusPendingForApprove.Tag)
	}
}

func TestIsConditionUnusable(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		tagStatus string
		want      bool
	}{
		{"activa", cmm.GenericStatusActive.Tag, false},
		{"inactiva", cmm.GenericStatusInactive.Tag, false},
		{"pendiente de aprobacion", cmm.GenericStatusPendingForApprove.Tag, false},
		{"no aprobada", cmm.GenericStatusNotApproved.Tag, true},
		{"eliminada", cmm.GenericStatusDead.Tag, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := models.IsConditionUnusable(tt.tagStatus); got != tt.want {
				t.Errorf("IsConditionUnusable(%s) = %v, se esperaba %v", tt.tagStatus, got, tt.want)
			}
		})
	}
}
