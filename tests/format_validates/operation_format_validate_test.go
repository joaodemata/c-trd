package format_validates_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	cmm "c_trd/common"
	fv "c_trd/format_validates"
	"c_trd/tests/testutil"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

// requireCode valida el codigo del trigger: nil si no se envio
func requireCode(t *testing.T, got *string, want *string) {
	t.Helper()
	if want == nil {
		if got != nil {
			t.Errorf("code = %q, se esperaba nil", *got)
		}
		return
	}
	if got == nil || *got != *want {
		t.Errorf("code = %v, se esperaba %q", got, *want)
	}
}

// validTriggerBody body valido para crear un trigger, cada caso modifica un campo
func validTriggerBody() map[string]any {
	return map[string]any{
		"tag":                    "TRIGGER-RSI",
		"name":                   "RSI",
		"description":            "RSI en sobreventa",
		"idAsset":                primitive.NewObjectID().Hex(),
		"idAction":               primitive.NewObjectID().Hex(),
		"idCandlestickTimeframe": primitive.NewObjectID().Hex(),
		"maxCandlestickQty":      6,
	}
}

func TestCreateTriggerFormatValidate(t *testing.T) {
	t.Parallel()

	repeatedID := primitive.NewObjectID().Hex()
	pineCode := "//@version=6\nindicator(\"RSI\")"

	tests := []struct {
		name           string
		edit           func(body map[string]any)
		wantNext       bool
		wantTracking   string
		wantConditions int
		wantCode       *string
	}{
		{name: "sin condiciones", edit: func(map[string]any) {}, wantNext: true},
		{name: "condiciones vacias", edit: func(b map[string]any) { b["conditions"] = []string{} }, wantNext: true},
		{name: "con condiciones", wantNext: true, wantConditions: 2, edit: func(b map[string]any) {
			b["conditions"] = []string{primitive.NewObjectID().Hex(), primitive.NewObjectID().Hex()}
		}},
		{name: "sin tag", edit: func(b map[string]any) { delete(b, "tag") }, wantTracking: "CC003"},
		{name: "sin nombre", edit: func(b map[string]any) { delete(b, "name") }, wantTracking: "CC003"},
		{name: "sin descripcion", edit: func(b map[string]any) { delete(b, "description") }, wantTracking: "CC003"},
		{name: "asset que no es ObjectID", edit: func(b map[string]any) { b["idAsset"] = "abc" }, wantTracking: "CC003"},
		{name: "sin accion", edit: func(b map[string]any) { delete(b, "idAction") }, wantTracking: "CC003"},
		{name: "temporalidad que no es ObjectID", edit: func(b map[string]any) { b["idCandlestickTimeframe"] = "1H" }, wantTracking: "CC003"},
		{name: "cero velas", edit: func(b map[string]any) { b["maxCandlestickQty"] = 0 }, wantTracking: "CC003"},
		{name: "velas negativas", edit: func(b map[string]any) { b["maxCandlestickQty"] = -3 }, wantTracking: "CC003"},
		{name: "velas como texto numerico", edit: func(b map[string]any) { b["maxCandlestickQty"] = "6" }, wantNext: true},
		{name: "velas como texto no numerico", edit: func(b map[string]any) { b["maxCandlestickQty"] = "seis" }, wantTracking: "CC001"},
		{name: "condicion que no es ObjectID", edit: func(b map[string]any) { b["conditions"] = []string{"abc"} }, wantTracking: "CC003"},
		{name: "condicion repetida", edit: func(b map[string]any) { b["conditions"] = []string{repeatedID, repeatedID} }, wantTracking: "CC003"},
		{name: "con codigo", edit: func(b map[string]any) { b["code"] = pineCode }, wantNext: true, wantCode: &pineCode},
		{name: "codigo muy largo", edit: func(b map[string]any) { b["code"] = strings.Repeat("a", 65537) }, wantTracking: "CC003"},
		{name: "codigo que no es texto", edit: func(b map[string]any) { b["code"] = 5 }, wantTracking: "CC001"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			body := validTriggerBody()
			tt.edit(body)
			encoded, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("json.Marshal: %v", err)
			}

			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(encoded)))
			rec := httptest.NewRecorder()
			spy := &testutil.NextSpy{}

			fv.CreateTriggerFormatValidate(spy).ServeHTTP(rec, req)

			if spy.Called != tt.wantNext {
				t.Fatalf("next llamado = %v, se esperaba %v (body: %s)", spy.Called, tt.wantNext, rec.Body.String())
			}

			if !tt.wantNext {
				if res := testutil.DecodeResponse(t, rec); res.Tracking != tt.wantTracking {
					t.Errorf("tracking = %s, se esperaba %s", res.Tracking, tt.wantTracking)
				}
				return
			}

			payload, errCtx := cmm.GetFromRequestContext[*fv.CreateTriggerFormat](spy.Request, "payload")
			testutil.RequireEmptyError(t, errCtx)
			if payload.Tag != "TRIGGER-RSI" || payload.MaxCandlestickQty != 6 {
				t.Errorf("payload = %+v, se esperaba tag TRIGGER-RSI y 6 velas", payload)
			}
			if len(payload.Conditions) != tt.wantConditions {
				t.Errorf("conditions = %d, se esperaban %d", len(payload.Conditions), tt.wantConditions)
			}
			requireCode(t, payload.Code, tt.wantCode)
		})
	}
}

func TestUpdateTriggerFormatValidate(t *testing.T) {
	t.Parallel()

	idTrigger := primitive.NewObjectID().Hex()
	pineCode := "//@version=6"

	tests := []struct {
		name         string
		edit         func(body map[string]any)
		wantNext     bool
		wantTracking string
		wantCode     *string
	}{
		{name: "valido", edit: func(map[string]any) {}, wantNext: true},
		{name: "con condiciones", wantNext: true, edit: func(b map[string]any) {
			b["conditions"] = []string{primitive.NewObjectID().Hex()}
		}},
		{name: "sin trigger", edit: func(b map[string]any) { delete(b, "idTrigger") }, wantTracking: "CC003"},
		{name: "trigger que no es ObjectID", edit: func(b map[string]any) { b["idTrigger"] = "abc" }, wantTracking: "CC003"},
		{name: "sin tag", edit: func(b map[string]any) { delete(b, "tag") }, wantTracking: "CC003"},
		{name: "sin asset", edit: func(b map[string]any) { delete(b, "idAsset") }, wantTracking: "CC003"},
		{name: "cero velas", edit: func(b map[string]any) { b["maxCandlestickQty"] = 0 }, wantTracking: "CC003"},
		{name: "velas como texto numerico", edit: func(b map[string]any) { b["maxCandlestickQty"] = "6" }, wantNext: true},
		{name: "velas como texto no numerico", edit: func(b map[string]any) { b["maxCandlestickQty"] = "seis" }, wantTracking: "CC001"},
		{name: "con codigo", edit: func(b map[string]any) { b["code"] = pineCode }, wantNext: true, wantCode: &pineCode},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			body := validTriggerBody()
			body["idTrigger"] = idTrigger
			tt.edit(body)
			encoded, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("json.Marshal: %v", err)
			}

			req := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(string(encoded)))
			rec := httptest.NewRecorder()
			spy := &testutil.NextSpy{}

			fv.UpdateTriggerFormatValidate(spy).ServeHTTP(rec, req)

			if spy.Called != tt.wantNext {
				t.Fatalf("next llamado = %v, se esperaba %v (body: %s)", spy.Called, tt.wantNext, rec.Body.String())
			}

			if !tt.wantNext {
				res := testutil.DecodeResponse(t, rec)
				if res.Tracking != tt.wantTracking {
					t.Errorf("tracking = %s, se esperaba %s", res.Tracking, tt.wantTracking)
				}
				return
			}

			payload, errCtx := cmm.GetFromRequestContext[*fv.UpdateTriggerFormat](spy.Request, "payload")
			testutil.RequireEmptyError(t, errCtx)
			if payload.IdTrigger != idTrigger || payload.Tag != "TRIGGER-RSI" || payload.MaxCandlestickQty != 6 {
				t.Errorf("payload = %+v, se esperaba el trigger %s con tag TRIGGER-RSI y 6 velas", payload, idTrigger)
			}
			requireCode(t, payload.Code, tt.wantCode)
		})
	}
}

// validConditionBody body valido para crear una condicion de cronjob, cada caso modifica un campo
func validConditionBody() map[string]any {
	return map[string]any{
		"tag":                "PUT-CALL-AAPL",
		"name":               "Put/Call AAPL",
		"description":        "Ratio alto o bajo",
		"idTypeCondition":    primitive.NewObjectID().Hex(),
		"idApi":              primitive.NewObjectID().Hex(),
		"parameters":         map[string]string{"symbol": "AAPL"},
		"callbackFunction":   "ProcessAlphaVantageData",
		"parametersCallback": map[string]string{"threshold": "60"},
		"intervalSeconds":    3600,
	}
}

func TestCreateConditionFormatValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		edit         func(body map[string]any)
		wantNext     bool
		wantTracking string
	}{
		{name: "valido", edit: func(map[string]any) {}, wantNext: true},
		{name: "sin parametros", edit: func(b map[string]any) { delete(b, "parameters") }, wantNext: true},
		{name: "intervalo minimo", edit: func(b map[string]any) { b["intervalSeconds"] = 60 }, wantNext: true},
		{name: "isWebhookOnly false", edit: func(b map[string]any) { b["isWebhookOnly"] = false }, wantNext: true},
		{name: "isWebhookOnly true", edit: func(b map[string]any) { b["isWebhookOnly"] = true }, wantNext: true},
		{name: "isWebhookOnly como texto false", edit: func(b map[string]any) { b["isWebhookOnly"] = "false" }, wantNext: true},
		{name: "isWebhookOnly como texto true", edit: func(b map[string]any) { b["isWebhookOnly"] = "true" }, wantNext: true},
		{name: "webhook sin api, parametros ni callback", edit: func(b map[string]any) {
			b["isWebhookOnly"] = true
			delete(b, "idApi")
			delete(b, "parameters")
			delete(b, "callbackFunction")
			delete(b, "parametersCallback")
		}, wantNext: true},
		{name: "webhook con codigo", edit: func(b map[string]any) { b["isWebhookOnly"] = true; b["code"] = "//@version=6" }, wantNext: true},
		{name: "webhook con codigo de 64 KB", edit: func(b map[string]any) { b["isWebhookOnly"] = true; b["code"] = strings.Repeat("a", 65536) }, wantNext: true},
		{name: "webhook con codigo mayor a 64 KB", edit: func(b map[string]any) { b["isWebhookOnly"] = true; b["code"] = strings.Repeat("a", 65537) }, wantTracking: "CC003"},
		{name: "webhook con codigo que no es texto", edit: func(b map[string]any) { b["isWebhookOnly"] = true; b["code"] = map[string]any{"a": 1} }, wantTracking: "CC001"},
		{name: "webhook sin intervalo", edit: func(b map[string]any) { b["isWebhookOnly"] = true; delete(b, "intervalSeconds") }, wantTracking: "CC003"},
		{name: "webhook con intervalo menor al ticker", edit: func(b map[string]any) { b["isWebhookOnly"] = true; b["intervalSeconds"] = 59 }, wantTracking: "CC003"},
		{name: "webhook sin tag", edit: func(b map[string]any) { b["isWebhookOnly"] = true; delete(b, "tag") }, wantTracking: "CC003"},
		{name: "webhook sin tipo de condicion", edit: func(b map[string]any) { b["isWebhookOnly"] = true; delete(b, "idTypeCondition") }, wantTracking: "CC003"},
		{name: "isWebhookOnly como texto no booleano", edit: func(b map[string]any) { b["isWebhookOnly"] = "no" }, wantTracking: "CC001"},
		{name: "sin api", edit: func(b map[string]any) { delete(b, "idApi") }, wantTracking: "CC003"},
		{name: "api que no es ObjectID", edit: func(b map[string]any) { b["idApi"] = "abc" }, wantTracking: "CC003"},
		{name: "sin tag", edit: func(b map[string]any) { delete(b, "tag") }, wantTracking: "CC003"},
		{name: "sin nombre", edit: func(b map[string]any) { delete(b, "name") }, wantTracking: "CC003"},
		{name: "sin descripcion", edit: func(b map[string]any) { delete(b, "description") }, wantTracking: "CC003"},
		{name: "sin tipo de condicion", edit: func(b map[string]any) { delete(b, "idTypeCondition") }, wantTracking: "CC003"},
		{name: "tipo de condicion que no es ObjectID", edit: func(b map[string]any) { b["idTypeCondition"] = "abc" }, wantTracking: "CC003"},
		{name: "sin parametros del callback", edit: func(b map[string]any) { delete(b, "parametersCallback") }, wantNext: true},
		{name: "parametro del callback numerico", edit: func(b map[string]any) { b["parametersCallback"] = map[string]any{"threshold": 60} }, wantTracking: "CC001"},
		{name: "sin callback", edit: func(b map[string]any) { delete(b, "callbackFunction") }, wantTracking: "CC003"},
		{name: "sin intervalo", edit: func(b map[string]any) { delete(b, "intervalSeconds") }, wantTracking: "CC003"},
		{name: "intervalo menor al ticker", edit: func(b map[string]any) { b["intervalSeconds"] = 59 }, wantTracking: "CC003"},
		{name: "intervalo negativo", edit: func(b map[string]any) { b["intervalSeconds"] = -60 }, wantTracking: "CC003"},
		{name: "intervalo como texto numerico", edit: func(b map[string]any) { b["intervalSeconds"] = "3600" }, wantNext: true},
		{name: "intervalo como texto menor al ticker", edit: func(b map[string]any) { b["intervalSeconds"] = "59" }, wantTracking: "CC003"},
		{name: "intervalo como texto no numerico", edit: func(b map[string]any) { b["intervalSeconds"] = "una hora" }, wantTracking: "CC001"},
		{name: "parametro numerico", edit: func(b map[string]any) { b["parameters"] = map[string]any{"limit": 5} }, wantTracking: "CC001"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			body := validConditionBody()
			tt.edit(body)
			encoded, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("json.Marshal: %v", err)
			}

			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(encoded)))
			rec := httptest.NewRecorder()
			spy := &testutil.NextSpy{}

			fv.CreateConditionFormatValidate(spy).ServeHTTP(rec, req)

			if spy.Called != tt.wantNext {
				t.Fatalf("next llamado = %v, se esperaba %v (body: %s)", spy.Called, tt.wantNext, rec.Body.String())
			}

			if !tt.wantNext {
				if res := testutil.DecodeResponse(t, rec); res.Tracking != tt.wantTracking {
					t.Errorf("tracking = %s, se esperaba %s", res.Tracking, tt.wantTracking)
				}
				return
			}

			payload, errCtx := cmm.GetFromRequestContext[*fv.CreateConditionFormat](spy.Request, "payload")
			testutil.RequireEmptyError(t, errCtx)
			if payload.Name != "Put/Call AAPL" || payload.Tag != "PUT-CALL-AAPL" || payload.IdTypeCondition == "" {
				t.Errorf("payload = %+v, se esperaban el tag, el nombre y el tipo enviados", payload)
			}
		})
	}
}

// TestVisibilityFormatValidate la visibilidad viene en el mismo body del trigger o la condicion y se inyecta en visibilityPayload
func TestVisibilityFormatValidate(t *testing.T) {
	t.Parallel()

	repeatedID := primitive.NewObjectID().Hex()

	tests := []struct {
		name         string
		edit         func(body map[string]any)
		wantNext     bool
		wantTracking string
		wantUsers    int
	}{
		{name: "sin usuarios permitidos", edit: func(map[string]any) {}, wantNext: true},
		{name: "con usuarios permitidos", wantNext: true, wantUsers: 2, edit: func(b map[string]any) {
			b["allowedUsers"] = []string{primitive.NewObjectID().Hex(), primitive.NewObjectID().Hex()}
		}},
		{name: "sin visibilidad", edit: func(b map[string]any) { delete(b, "idTypeVisibility") }, wantTracking: "CC003"},
		{name: "visibilidad que no es ObjectID", edit: func(b map[string]any) { b["idTypeVisibility"] = "PUBLIC" }, wantTracking: "CC003"},
		{name: "usuario permitido que no es ObjectID", edit: func(b map[string]any) { b["allowedUsers"] = []string{"jmata"} }, wantTracking: "CC003"},
		{name: "usuario permitido repetido", edit: func(b map[string]any) { b["allowedUsers"] = []string{repeatedID, repeatedID} }, wantTracking: "CC003"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Body completo de un trigger con su visibilidad, como lo envia el frontend
			body := validTriggerBody()
			body["idTypeVisibility"] = primitive.NewObjectID().Hex()
			tt.edit(body)
			encoded, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("json.Marshal: %v", err)
			}

			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(encoded)))
			rec := httptest.NewRecorder()
			spy := &testutil.NextSpy{}

			fv.CreateTriggerFormatValidate(fv.VisibilityFormatValidate(spy)).ServeHTTP(rec, req)

			if spy.Called != tt.wantNext {
				t.Fatalf("next llamado = %v, se esperaba %v (body: %s)", spy.Called, tt.wantNext, rec.Body.String())
			}

			if !tt.wantNext {
				if res := testutil.DecodeResponse(t, rec); res.Tracking != tt.wantTracking {
					t.Errorf("tracking = %s, se esperaba %s", res.Tracking, tt.wantTracking)
				}
				return
			}

			visibility, errCtx := cmm.GetFromRequestContext[*fv.VisibilityFormat](spy.Request, "visibilityPayload")
			testutil.RequireEmptyError(t, errCtx)
			if visibility.IdTypeVisibility != body["idTypeVisibility"] || len(visibility.AllowedUsers) != tt.wantUsers {
				t.Errorf("visibilidad = %+v, se esperaba %v con %d usuarios", visibility, body["idTypeVisibility"], tt.wantUsers)
			}
			// El payload del trigger sigue disponible para su data validate
			_, errCtx = cmm.GetFromRequestContext[*fv.CreateTriggerFormat](spy.Request, "payload")
			testutil.RequireEmptyError(t, errCtx)
		})
	}
}

// runFormatValidate envia el body al middleware y retorna si llamo a next y el tracking de la respuesta
func runFormatValidate(t *testing.T, middleware func(http.Handler) http.Handler, body map[string]any) (*testutil.NextSpy, string) {
	t.Helper()

	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(encoded)))
	rec := httptest.NewRecorder()
	spy := &testutil.NextSpy{}
	middleware(spy).ServeHTTP(rec, req)
	if spy.Called {
		return spy, ""
	}
	return spy, testutil.DecodeResponse(t, rec).Tracking
}

func TestCreateAgentThesisFormatValidate(t *testing.T) {
	t.Parallel()

	valid := func() map[string]any {
		return map[string]any{
			"idAsset":  primitive.NewObjectID().Hex(),
			"idAction": primitive.NewObjectID().Hex(),
			"thesis":   "BTC en miedo extremo sobre el soporte semanal, horizonte 3 meses",
		}
	}

	tests := []struct {
		name         string
		edit         func(body map[string]any)
		wantTracking string
	}{
		{"valida", func(map[string]any) {}, ""},
		{"sin tesis", func(b map[string]any) { delete(b, "thesis") }, "CC003"},
		{"tesis corta", func(b map[string]any) { b["thesis"] = "comprar" }, "CC003"},
		{"tesis larga", func(b map[string]any) { b["thesis"] = strings.Repeat("a", 2001) }, "CC003"},
		{"asset que no es ObjectID", func(b map[string]any) { b["idAsset"] = "BTC" }, "CC003"},
		{"sin accion", func(b map[string]any) { delete(b, "idAction") }, "CC003"},
		{"del agente", func(b map[string]any) {
			b["rationale"] = "Los tipos reales bajaron 40pb en el mes segun FRED"
			b["proposedBy"] = "MACROECONOMIST"
		}, ""},
		{"rationale corto", func(b map[string]any) { b["rationale"] = "porque si" }, "CC003"},
		{"rationale largo", func(b map[string]any) { b["rationale"] = strings.Repeat("a", 4001) }, "CC003"},
		{"rol desconocido", func(b map[string]any) { b["proposedBy"] = "CTO" }, "CC003"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			body := valid()
			tt.edit(body)
			_, tracking := runFormatValidate(t, fv.CreateAgentThesisFormatValidate, body)
			if tracking != tt.wantTracking {
				t.Errorf("tracking = %q, se esperaba %q", tracking, tt.wantTracking)
			}
		})
	}
}

func TestFinishAgentRunFormatValidate(t *testing.T) {
	t.Parallel()

	valid := func() map[string]any {
		return map[string]any{
			"idRun":     primitive.NewObjectID().Hex(),
			"tagStatus": "RUN-SUCCESS",
			"steps": []map[string]any{{
				"agent": "CONDITION_DESIGNER", "attempt": 1, "problems": []string{},
				"output": map[string]any{"status": "OK", "conditions": []any{map[string]any{"intervalSeconds": "3600", "parametersCallback": map[string]any{"threshold": "25"}}}},
			}},
			"conditions": []string{primitive.NewObjectID().Hex()},
			"idTrigger":  primitive.NewObjectID().Hex(),
		}
	}

	tests := []struct {
		name         string
		edit         func(body map[string]any)
		wantTracking string
	}{
		{"valida", func(map[string]any) {}, ""},
		{"sin pasos ni trigger", func(b map[string]any) { delete(b, "steps"); delete(b, "idTrigger"); delete(b, "conditions") }, ""},
		{"con requeue", func(b map[string]any) { b["tagStatus"] = "RUN-FAILED"; b["requeue"] = true; b["error"] = "sin uso" }, ""},
		{"status en ejecucion", func(b map[string]any) { b["tagStatus"] = "RUN-RUNNING" }, "CC003"},
		{"agente desconocido", func(b map[string]any) {
			b["steps"] = []map[string]any{{"agent": "OTRO", "attempt": 1}}
		}, "CC003"},
		{"intento cero", func(b map[string]any) {
			b["steps"] = []map[string]any{{"agent": "PINE_AUTHOR", "attempt": 0}}
		}, "CC003"},
		{"condicion repetida", func(b map[string]any) {
			id := primitive.NewObjectID().Hex()
			b["conditions"] = []string{id, id}
		}, "CC003"},
		{"error muy largo", func(b map[string]any) { b["error"] = strings.Repeat("e", 4001) }, "CC003"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			body := valid()
			tt.edit(body)
			spy, tracking := runFormatValidate(t, fv.FinishAgentRunFormatValidate, body)
			if tracking != tt.wantTracking {
				t.Fatalf("tracking = %q, se esperaba %q", tracking, tt.wantTracking)
			}
			if tt.name != "valida" {
				return
			}

			// La salida del agente se guarda tal cual, sin convertir los textos numericos
			payload, errCtx := cmm.GetFromRequestContext[*fv.FinishAgentRunFormat](spy.Request, "payload")
			testutil.RequireEmptyError(t, errCtx)
			conditions := payload.Steps[0].Output["conditions"].([]any)
			if conditions[0].(map[string]any)["intervalSeconds"] != "3600" {
				t.Errorf("output = %v, se esperaba conservar el texto", payload.Steps[0].Output)
			}
		})
	}
}

func TestJudgeAgentTriggerFormatValidate(t *testing.T) {
	t.Parallel()

	valid := func() map[string]any {
		return map[string]any{
			"idTrigger":    primitive.NewObjectID().Hex(),
			"decision":     "CHANGES_REQUESTED",
			"comment":      "Stop muy ajustado",
			"steps":        []map[string]any{{"agent": "FINANCIAL_JUDGE", "attempt": 1, "problems": []string{}, "output": map[string]any{"decision": "CHANGES_REQUESTED"}}},
			"idNewTrigger": primitive.NewObjectID().Hex(),
			"conditions":   []string{primitive.NewObjectID().Hex()},
		}
	}

	tests := []struct {
		name         string
		edit         func(body map[string]any)
		wantTracking string
	}{
		{"valida", func(map[string]any) {}, ""},
		{"aprobado sin trigger nuevo", func(b map[string]any) { b["decision"] = "APPROVED"; delete(b, "idNewTrigger"); delete(b, "conditions") }, ""},
		{"decision desconocida", func(b map[string]any) { b["decision"] = "APPROVE" }, "CC003"},
		{"sin comentario", func(b map[string]any) { delete(b, "comment") }, "CC003"},
		{"comentario muy largo", func(b map[string]any) { b["comment"] = strings.Repeat("c", 4001) }, "CC003"},
		{"sin pasos", func(b map[string]any) { b["steps"] = []map[string]any{} }, "CC003"},
		{"trigger nuevo invalido", func(b map[string]any) { b["idNewTrigger"] = "no-es-un-id" }, "CC003"},
		{"sin trigger", func(b map[string]any) { delete(b, "idTrigger") }, "CC003"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			body := valid()
			tt.edit(body)
			if _, tracking := runFormatValidate(t, fv.JudgeAgentTriggerFormatValidate, body); tracking != tt.wantTracking {
				t.Fatalf("tracking = %q, se esperaba %q", tracking, tt.wantTracking)
			}
		})
	}
}

func TestCreateAgentProposalFormatValidate(t *testing.T) {
	t.Parallel()

	valid := func() map[string]any {
		return map[string]any{
			"tagType":    "PROPOSAL-CALLBACK",
			"proposedBy": "CTO",
			"title":      "Callback de spread de credito",
			"rationale":  "El Condition Designer pidio un callback de spread HY en 3 corridas",
			"payload":    map[string]any{"name": "CreditSpreadAbove", "threshold": "4.5"},
			"evidence":   []string{"missingCallbacks de las corridas 12, 14 y 15"},
		}
	}

	tests := []struct {
		name         string
		edit         func(body map[string]any)
		wantTracking string
	}{
		{"valida", func(map[string]any) {}, ""},
		{"sin payload ni evidencia", func(b map[string]any) { delete(b, "payload"); delete(b, "evidence") }, ""},
		{"retirar condicion", func(b map[string]any) {
			b["tagType"] = "PROPOSAL-CONDITION-RETIRE"
			b["idCondition"] = primitive.NewObjectID().Hex()
		}, ""},
		{"tipo desconocido", func(b map[string]any) { b["tagType"] = "PROPOSAL-THESIS" }, "CC003"},
		{"rol desconocido", func(b map[string]any) { b["proposedBy"] = "PROGRAMMER" }, "CC003"},
		{"sin titulo", func(b map[string]any) { delete(b, "title") }, "CC003"},
		{"rationale corto", func(b map[string]any) { b["rationale"] = "porque si" }, "CC003"},
		{"condicion invalida", func(b map[string]any) { b["idCondition"] = "RSI" }, "CC003"},
		{"demasiada evidencia", func(b map[string]any) {
			evidence := make([]string, 21)
			for i := range evidence {
				evidence[i] = "dato"
			}
			b["evidence"] = evidence
		}, "CC003"},
		{"evidencia vacia", func(b map[string]any) { b["evidence"] = []string{""} }, "CC003"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			body := valid()
			tt.edit(body)
			spy, tracking := runFormatValidate(t, fv.CreateAgentProposalFormatValidate, body)
			if tracking != tt.wantTracking {
				t.Fatalf("tracking = %q, se esperaba %q", tracking, tt.wantTracking)
			}
			if tt.name != "valida" {
				return
			}

			// El payload se guarda tal cual, sin convertir los textos numericos
			payload, errCtx := cmm.GetFromRequestContext[*fv.CreateAgentProposalFormat](spy.Request, "payload")
			testutil.RequireEmptyError(t, errCtx)
			if payload.Payload["threshold"] != "4.5" {
				t.Errorf("payload = %v, se esperaba conservar el texto", payload.Payload)
			}
		})
	}
}

func TestReviewFormatValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		middleware   func(http.Handler) http.Handler
		body         map[string]any
		wantTracking string
	}{
		{"aprobar condicion", fv.ReviewConditionFormatValidate, map[string]any{"idCondition": primitive.NewObjectID().Hex(), "decision": "APPROVE"}, ""},
		{"rechazar trigger", fv.ReviewTriggerFormatValidate, map[string]any{"idTrigger": primitive.NewObjectID().Hex(), "decision": "REJECT", "comment": "Duplica un trigger activo"}, ""},
		{"rechazar trigger sin motivo", fv.ReviewTriggerFormatValidate, map[string]any{"idTrigger": primitive.NewObjectID().Hex(), "decision": "REJECT"}, "CC003"},
		{"decision desconocida", fv.ReviewTriggerFormatValidate, map[string]any{"idTrigger": primitive.NewObjectID().Hex(), "decision": "PENDING"}, "CC003"},
		{"sin condicion", fv.ReviewConditionFormatValidate, map[string]any{"decision": "APPROVE"}, "CC003"},
		{"rechazar condicion sin motivo", fv.ReviewConditionFormatValidate, map[string]any{"idCondition": primitive.NewObjectID().Hex(), "decision": "REJECT"}, "CC003"},
		{"rechazar condicion con motivo", fv.ReviewConditionFormatValidate, map[string]any{"idCondition": primitive.NewObjectID().Hex(), "decision": "REJECT", "comment": "Umbral demasiado bajo"}, ""},
		{"aprobar trigger con comentario", fv.ReviewTriggerFormatValidate, map[string]any{"idTrigger": primitive.NewObjectID().Hex(), "decision": "APPROVE", "comment": "Bien"}, ""},
		{"comentario largo", fv.ReviewTriggerFormatValidate, map[string]any{"idTrigger": primitive.NewObjectID().Hex(), "decision": "REJECT", "comment": strings.Repeat("c", 2001)}, "CC003"},
		{"aprobar propuesta", fv.ReviewAgentProposalFormatValidate, map[string]any{"idProposal": primitive.NewObjectID().Hex(), "decision": "APPROVE"}, ""},
		{"rechazar propuesta sin motivo", fv.ReviewAgentProposalFormatValidate, map[string]any{"idProposal": primitive.NewObjectID().Hex(), "decision": "REJECT"}, "CC003"},
		{"rechazar propuesta con motivo", fv.ReviewAgentProposalFormatValidate, map[string]any{"idProposal": primitive.NewObjectID().Hex(), "decision": "REJECT", "comment": "Ya lo cubre otro trigger"}, ""},
		{"propuesta sin id", fv.ReviewAgentProposalFormatValidate, map[string]any{"decision": "APPROVE"}, "CC003"},
		{"borrar tesis", fv.DeleteAgentThesisFormatValidate, map[string]any{"idThesis": primitive.NewObjectID().Hex()}, ""},
		{"borrar tesis sin id", fv.DeleteAgentThesisFormatValidate, map[string]any{}, "CC003"},
		{"eliminar condicion", fv.DeleteConditionFormatValidate, map[string]any{"idCondition": primitive.NewObjectID().Hex()}, ""},
		{"eliminar condicion sin id", fv.DeleteConditionFormatValidate, map[string]any{}, "CC003"},
		{"revivir condicion id invalido", fv.ReviveConditionFormatValidate, map[string]any{"idCondition": "no-es-un-id"}, "CC003"},
		{"revivir condicion", fv.ReviveConditionFormatValidate, map[string]any{"idCondition": primitive.NewObjectID().Hex()}, ""},
		{"eliminar trigger", fv.DeleteTriggerFormatValidate, map[string]any{"idTrigger": primitive.NewObjectID().Hex()}, ""},
		{"eliminar trigger sin id", fv.DeleteTriggerFormatValidate, map[string]any{}, "CC003"},
		{"revivir trigger", fv.ReviveTriggerFormatValidate, map[string]any{"idTrigger": primitive.NewObjectID().Hex()}, ""},
		{"revivir trigger id invalido", fv.ReviveTriggerFormatValidate, map[string]any{"idTrigger": "123"}, "CC003"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, tracking := runFormatValidate(t, tt.middleware, tt.body)
			if tracking != tt.wantTracking {
				t.Errorf("tracking = %q, se esperaba %q", tracking, tt.wantTracking)
			}
		})
	}
}

func TestPortfolioFormatValidate(t *testing.T) {
	t.Parallel()

	valid := func() map[string]any {
		return map[string]any{
			"idPortfolio": primitive.NewObjectID().Hex(),
			"tag":         "PORTFOLIO-LARGO-PLAZO",
			"name":        "Largo plazo",
			"description": "Inversiones a mas de un año",
		}
	}

	tests := []struct {
		name         string
		middleware   func(http.Handler) http.Handler
		edit         func(body map[string]any)
		wantTracking string
	}{
		{"crear valido", fv.CreatePortfolioFormatValidate, func(map[string]any) {}, ""},
		{"crear sin descripcion", fv.CreatePortfolioFormatValidate, func(b map[string]any) { delete(b, "description") }, ""},
		{"crear sin tag", fv.CreatePortfolioFormatValidate, func(b map[string]any) { delete(b, "tag") }, "CC003"},
		{"crear sin nombre", fv.CreatePortfolioFormatValidate, func(b map[string]any) { delete(b, "name") }, "CC003"},
		{"crear tag largo", fv.CreatePortfolioFormatValidate, func(b map[string]any) { b["tag"] = strings.Repeat("A", 65) }, "CC003"},
		{"actualizar valido", fv.UpdatePortfolioFormatValidate, func(map[string]any) {}, ""},
		{"actualizar sin portfolio", fv.UpdatePortfolioFormatValidate, func(b map[string]any) { delete(b, "idPortfolio") }, "CC003"},
		{"borrar valido", fv.DeletePortfolioFormatValidate, func(map[string]any) {}, ""},
		{"borrar portfolio que no es ObjectID", fv.DeletePortfolioFormatValidate, func(b map[string]any) { b["idPortfolio"] = "abc" }, "CC003"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			body := valid()
			tt.edit(body)
			_, tracking := runFormatValidate(t, tt.middleware, body)
			if tracking != tt.wantTracking {
				t.Errorf("tracking = %q, se esperaba %q", tracking, tt.wantTracking)
			}
		})
	}
}

func TestCreatePortfolioTransactionFormatValidate(t *testing.T) {
	t.Parallel()

	valid := func() map[string]any {
		return map[string]any{
			"idPortfolio":       primitive.NewObjectID().Hex(),
			"idTypeTransaction": primitive.NewObjectID().Hex(),
			"idAsset":           primitive.NewObjectID().Hex(),
			"quantity":          0.5,
			"unitPrice":         60000,
			"fee":               15,
			"executedAt":        "2026-10-01T10:00:00Z",
		}
	}

	tests := []struct {
		name         string
		edit         func(body map[string]any)
		wantTracking string
	}{
		{"compra valida", func(map[string]any) {}, ""},
		{"deposito sin asset", func(b map[string]any) {
			delete(b, "idAsset")
			delete(b, "quantity")
			delete(b, "unitPrice")
			b["value"] = 1000
		}, ""},
		{"ligada a una oportunidad", func(b map[string]any) { b["idOpportunity"] = primitive.NewObjectID().Hex() }, ""},
		{"montos como texto numerico", func(b map[string]any) { b["quantity"] = "0.5"; b["fee"] = "15" }, ""},
		{"fecha con zona horaria", func(b map[string]any) { b["executedAt"] = "2026-10-01T10:00:00+02:00" }, ""},
		{"sin portfolio", func(b map[string]any) { delete(b, "idPortfolio") }, "CC003"},
		{"sin tipo", func(b map[string]any) { delete(b, "idTypeTransaction") }, "CC003"},
		{"asset que no es ObjectID", func(b map[string]any) { b["idAsset"] = "BTC" }, "CC003"},
		{"oportunidad que no es ObjectID", func(b map[string]any) { b["idOpportunity"] = "abc" }, "CC003"},
		{"cantidad negativa", func(b map[string]any) { b["quantity"] = -1 }, "CC003"},
		{"precio negativo", func(b map[string]any) { b["unitPrice"] = -1 }, "CC003"},
		{"value negativo", func(b map[string]any) { b["value"] = -1 }, "CC003"},
		{"comision negativa", func(b map[string]any) { b["fee"] = -0.1 }, "CC003"},
		{"sin fecha de ejecucion", func(b map[string]any) { delete(b, "executedAt") }, "CC003"},
		{"comentario largo", func(b map[string]any) { b["comment"] = strings.Repeat("a", 1001) }, "CC003"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			body := valid()
			tt.edit(body)
			_, tracking := runFormatValidate(t, fv.CreatePortfolioTransactionFormatValidate, body)
			if tracking != tt.wantTracking {
				t.Errorf("tracking = %q, se esperaba %q", tracking, tt.wantTracking)
			}
		})
	}
}

func TestUpdateAndDeletePortfolioTransactionFormatValidate(t *testing.T) {
	t.Parallel()

	valid := func() map[string]any {
		return map[string]any{
			"idTransaction":     primitive.NewObjectID().Hex(),
			"idTypeTransaction": primitive.NewObjectID().Hex(),
			"value":             250,
			"executedAt":        "2026-10-01T10:00:00Z",
		}
	}

	tests := []struct {
		name         string
		middleware   func(http.Handler) http.Handler
		edit         func(body map[string]any)
		wantTracking string
	}{
		{"actualizar valido", fv.UpdatePortfolioTransactionFormatValidate, func(map[string]any) {}, ""},
		{"actualizar sin transaccion", fv.UpdatePortfolioTransactionFormatValidate, func(b map[string]any) { delete(b, "idTransaction") }, "CC003"},
		{"actualizar comision negativa", fv.UpdatePortfolioTransactionFormatValidate, func(b map[string]any) { b["fee"] = -1 }, "CC003"},
		{"borrar valido", fv.DeletePortfolioTransactionFormatValidate, func(map[string]any) {}, ""},
		{"borrar transaccion que no es ObjectID", fv.DeletePortfolioTransactionFormatValidate, func(b map[string]any) { b["idTransaction"] = "abc" }, "CC003"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			body := valid()
			tt.edit(body)
			_, tracking := runFormatValidate(t, tt.middleware, body)
			if tracking != tt.wantTracking {
				t.Errorf("tracking = %q, se esperaba %q", tracking, tt.wantTracking)
			}
		})
	}
}

func TestCreateAgentCompanyRunFormatValidate(t *testing.T) {
	t.Parallel()

	valid := func() map[string]any {
		return map[string]any{
			"tagStatus": "RUN-SUCCESS",
			"startedAt": "2026-12-10T20:00:00Z",
			"memo":      "Semana tranquila, sin tesis nuevas",
			"ideas": []map[string]any{{
				"ideaId": "MACROECONOMIST-1", "role": "MACROECONOMIST", "kind": "THESIS", "title": "BTC en miedo",
				"rationale": "Miedo extremo hace tres semanas", "confidence": "LOW",
			}},
			"discarded": []map[string]any{{"ideaId": "MACROECONOMIST-1", "reason": "muestra chica"}},
			"theses":    []string{primitive.NewObjectID().Hex()},
			"proposals": []string{},
			"errors":    []string{},
			"steps":     []map[string]any{{"agent": "CEO", "attempt": 1, "output": map[string]any{"memo": "x"}, "problems": []string{}}},
		}
	}

	tests := []struct {
		name         string
		edit         func(body map[string]any)
		wantTracking string
	}{
		{"valida", func(map[string]any) {}, ""},
		{"fallida sin memo", func(b map[string]any) { b["tagStatus"] = "RUN-FAILED"; b["memo"] = "" }, ""},
		{"exitosa sin memo", func(b map[string]any) { b["memo"] = "" }, "CC003"},
		{"memo largo", func(b map[string]any) { b["memo"] = strings.Repeat("a", 3501) }, "CC003"},
		{"status de una tesis", func(b map[string]any) { b["tagStatus"] = "RUN-NEEDS-INPUT" }, "CC003"},
		{"sin inicio", func(b map[string]any) { delete(b, "startedAt") }, "CC003"},
		{"agente del pipeline", func(b map[string]any) { b["steps"] = []map[string]any{{"agent": "PINE_AUTHOR", "attempt": 1}} }, "CC003"},
		{"tesis que no es ObjectID", func(b map[string]any) { b["theses"] = []string{"1"} }, "CC003"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			body := valid()
			tt.edit(body)
			if _, tracking := runFormatValidate(t, fv.CreateAgentCompanyRunFormatValidate, body); tracking != tt.wantTracking {
				t.Errorf("tracking = %q, se esperaba %q", tracking, tt.wantTracking)
			}
		})
	}
}

func TestAgentRunRequestFormatValidates(t *testing.T) {
	t.Parallel()

	id := primitive.NewObjectID().Hex()
	tests := []struct {
		name         string
		middleware   func(http.Handler) http.Handler
		body         map[string]any
		wantTracking string
	}{
		{"instruccion valida", fv.CreateAgentInstructionFormatValidate, map[string]any{"instruction": "Estudiar el oro como cobertura"}, ""},
		{"instruccion corta", fv.CreateAgentInstructionFormatValidate, map[string]any{"instruction": "oro"}, "CC003"},
		{"instruccion larga", fv.CreateAgentInstructionFormatValidate, map[string]any{"instruction": strings.Repeat("a", 1001)}, "CC003"},
		{"borrar instruccion", fv.DeleteAgentInstructionFormatValidate, map[string]any{"idInstruction": id}, ""},
		{"borrar instruccion sin id", fv.DeleteAgentInstructionFormatValidate, map[string]any{"idInstruction": "x"}, "CC003"},
		{"corrida de la empresa", fv.CreateAgentRunRequestFormatValidate, map[string]any{"tagFlow": "REQUEST-FLOW-COMPANY"}, ""},
		{"corrida de la empresa con instruccion", fv.CreateAgentRunRequestFormatValidate, map[string]any{"tagFlow": "REQUEST-FLOW-COMPANY", "instruction": "Estudiar el oro como cobertura"}, ""},
		{"corrida de los agentes", fv.CreateAgentRunRequestFormatValidate, map[string]any{"tagFlow": "REQUEST-FLOW-AGENTS"}, ""},
		{"corrida sin flujo", fv.CreateAgentRunRequestFormatValidate, map[string]any{}, "CC003"},
		{"corrida de flujo desconocido", fv.CreateAgentRunRequestFormatValidate, map[string]any{"tagFlow": "COMPANY"}, "CC003"},
		{"corrida con instruccion corta", fv.CreateAgentRunRequestFormatValidate, map[string]any{"tagFlow": "REQUEST-FLOW-COMPANY", "instruction": "oro"}, "CC003"},
		{"cancelar corrida", fv.DeleteAgentRunRequestFormatValidate, map[string]any{"idRequest": id}, ""},
		{"cerrar terminada", fv.FinishAgentRunRequestFormatValidate, map[string]any{"idRequest": id, "tagStatus": "REQUEST-DONE"}, ""},
		{"cerrar fallida con motivo", fv.FinishAgentRunRequestFormatValidate, map[string]any{"idRequest": id, "tagStatus": "REQUEST-FAILED", "error": "Claude no respondio"}, ""},
		{"cerrar fallida sin motivo", fv.FinishAgentRunRequestFormatValidate, map[string]any{"idRequest": id, "tagStatus": "REQUEST-FAILED"}, "CC003"},
		{"cerrar como pendiente", fv.FinishAgentRunRequestFormatValidate, map[string]any{"idRequest": id, "tagStatus": "REQUEST-PENDING"}, "CC003"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, tracking := runFormatValidate(t, tt.middleware, tt.body)
			if tracking != tt.wantTracking {
				t.Errorf("tracking = %q, se esperaba %q", tracking, tt.wantTracking)
			}
		})
	}
}
