package agents_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"c_trd/agents"
	cmm "c_trd/common"
	"c_trd/models"
	"c_trd/providers"
	"c_trd/tests/testutil"
)

var snapshotTime = time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)

// snapshotServer c-trd falso con los listados que lee el snapshot; guarda la ventana (days) pedida a cada ruta
func snapshotServer(t *testing.T, failPath string) (*agents.CtrdClient, map[string]string) {
	t.Helper()

	var mu sync.Mutex
	daysByPath := map[string]string{}
	value := 22.5

	mux := http.NewServeMux()
	mux.HandleFunc("POST /auth/login", func(w http.ResponseWriter, r *http.Request) {
		respond(w, "SUCCESS", map[string]any{"token": "tkn"})
	})
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tkn" {
			t.Errorf("%s sin el token de la sesion", r.URL.Path)
		}
		mu.Lock()
		daysByPath[r.URL.Path] = r.URL.Query().Get("days")
		mu.Unlock()

		if r.URL.Path == failPath {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			json.NewEncoder(w).Encode(map[string]any{"status": "FAIL", "message": "sin permisos", "tracking": "DVAUTH010"})
			return
		}

		switch r.URL.Path {
		case "/list/assets":
			respond(w, "SUCCESS", map[string]any{"page": 2, "assets": []map[string]any{
				{"tag": "ETH", "name": "Ethereum", "typeTag": "CRYPTO", "tagStatus": "STATUS-ACTIVE"},
				{"tag": "BTC", "name": "Bitcoin", "typeTag": "CRYPTO", "tagStatus": "STATUS-ACTIVE"},
			}})
		case "/list/catalogs":
			if got := r.URL.Query().Get("typeCatalog"); got != cmm.CatalogTypeAction {
				t.Errorf("typeCatalog = %q, se esperaba %q", got, cmm.CatalogTypeAction)
			}
			respond(w, "SUCCESS", map[string]any{"catalogs": []map[string]any{
				{"id": fakeIDAction, "tag": cmm.ActionTagShort, "name": "Corto"},
				{"id": fakeIDRun, "tag": "HEDGING", "name": "Cobertura"},
				{"id": fakeIDThesis, "tag": cmm.ActionTagAccumulation, "name": "Acumulacion", "description": "Compras parciales"},
			}})
		case "/list/conditions":
			respond(w, "SUCCESS", map[string]any{"page": 3, "conditions": []map[string]any{
				{"id": fakeIDCondition, "tag": "FNG-BELOW-25", "description": strings.Repeat("d", 400), "callbackFunction": "FearAndGreedBelow", "tagStatus": cmm.GenericStatusActive.Tag},
				{"id": fakeIDTrigger, "tag": "RECHAZADA", "tagStatus": cmm.GenericStatusNotApproved.Tag, "parametersCallback": map[string]any{"threshold": 10}},
				{"id": fakeIDRun, "tag": "BORRADA", "tagStatus": cmm.GenericStatusDead.Tag},
			}})
		case "/list/triggers":
			respond(w, "SUCCESS", map[string]any{"page": 1, "triggers": []map[string]any{{
				"id": fakeIDTrigger, "tag": "BTC-PULLBACK", "tagAsset": "BTC", "tagAction": "BUY", "tagCandlestickTimeframe": "1-DAY",
				"pineCode": "//@version=6 muy largo", "conditions": []map[string]any{{"idCondition": fakeIDCondition}},
			}}})
		case "/list/apis":
			respond(w, "SUCCESS", map[string]any{"page": 2, "apis": []map[string]any{
				{"id": fakeIDApi, "tag": "FRED-SERIES", "name": "FRED", "responseFormat": cmm.ResponseFormatFredSeriesObservations, "parameters": []map[string]any{
					{"name": "series_id", "options": map[string]any{"source": "STATIC", "values": []map[string]any{{"value": "WALCL", "label": "Balance"}, {"value": "UNRATE", "label": "Desempleo"}}}},
					{"name": "observation_start", "options": nil},
				}},
				{"id": fakeIDAction, "tag": "CMC-FNG", "name": "Fear and Greed", "responseFormat": cmm.ResponseFormatCoinMarketCapFearGreed},
			}})
		case "/list/agent_signals":
			respond(w, "SUCCESS", map[string]any{"signals": []map[string]any{{"idCondition": fakeIDCondition, "tagCondition": "FNG-BELOW-25", "value": value}}})
		case "/list/agent_performance":
			respond(w, "SUCCESS", map[string]any{"performance": []map[string]any{{"idTrigger": fakeIDTrigger, "tagTrigger": "BTC-PULLBACK", "opportunities": map[string]any{"finished": 2}}}})
		case "/list/agent_history":
			respond(w, "SUCCESS", map[string]any{"history": map[string]any{
				"theses":    []map[string]any{{"id": fakeIDThesis, "thesis": "BTC en miedo", "origin": "AGENT"}},
				"runs":      []map[string]any{{"id": fakeIDRun, "reviews": []map[string]any{{"decision": "REJECT", "comment": "ya existe"}}}},
				"proposals": []map[string]any{},
			}})
		default:
			t.Errorf("ruta inesperada %s", r.URL.Path)
			http.NotFound(w, r)
		}
	})

	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	client := agents.NewCtrdClient(server.URL)
	testutil.RequireEmptyError(t, client.Login(context.Background(), "claude", "secret"))
	return client, daysByPath
}

func TestBuildSnapshot(t *testing.T) {
	t.Parallel()

	client, daysByPath := snapshotServer(t, "")

	snapshot, err := agents.BuildSnapshot(context.Background(), client, snapshotTime)
	testutil.RequireEmptyError(t, err)

	if !snapshot.GeneratedAt.Equal(snapshotTime) || len(snapshot.Truncated) != 0 {
		t.Errorf("generatedAt = %v truncated = %v", snapshot.GeneratedAt, snapshot.Truncated)
	}
	if len(snapshot.Assets) != 2 || snapshot.Assets[0].Tag != "BTC" {
		t.Errorf("assets = %+v, se esperaban ordenados por tag", snapshot.Assets)
	}

	// Solo las del catalogo, con su sentido y sin la que el codigo no reconoce
	wantActions := []agents.SnapshotAction{
		{Tag: cmm.ActionTagAccumulation, Name: "Acumulacion", Description: "Compras parciales", Direction: agents.SnapshotDirectionLong},
		{Tag: cmm.ActionTagShort, Name: "Corto", Direction: agents.SnapshotDirectionShort},
	}
	if !slices.Equal(snapshot.Actions, wantActions) {
		t.Errorf("acciones = %+v, se esperaba %+v", snapshot.Actions, wantActions)
	}

	// Sin la eliminada; la no aprobada se conserva para que no se vuelva a proponer
	if len(snapshot.Conditions) != 2 {
		t.Fatalf("condiciones = %+v, se esperaban 2 (sin la STATUS-DEAD)", snapshot.Conditions)
	}
	tags := []string{snapshot.Conditions[0].Tag, snapshot.Conditions[1].Tag}
	if !slices.Contains(tags, "RECHAZADA") || slices.Contains(tags, "BORRADA") {
		t.Errorf("tags = %v", tags)
	}
	for _, condition := range snapshot.Conditions {
		if condition.ParametersCallback == nil {
			t.Errorf("%s: parametersCallback nil, se esperaba {}", condition.Tag)
		}
		if len([]rune(condition.Description)) > 303 {
			t.Errorf("%s: descripcion sin recortar (%d)", condition.Tag, len(condition.Description))
		}
	}

	if len(snapshot.Triggers) != 1 || snapshot.Triggers[0].Timeframe != "1-DAY" || len(snapshot.Triggers[0].IDConditions) != 1 || snapshot.Triggers[0].IDConditions[0] != fakeIDCondition {
		t.Errorf("triggers = %+v", snapshot.Triggers)
	}
	// Callbacks del registro y valores permitidos de cada API, para no proponer lo que ya existe
	slope := slices.IndexFunc(snapshot.Callbacks, func(c agents.SnapshotCallback) bool { return c.ID == "FredSeriesSlopeAbove" })
	if len(snapshot.Callbacks) != len(providers.FunctionRegistry) || slope < 0 || !slices.Contains(snapshot.Callbacks[slope].Parameters, "minSlope") {
		t.Errorf("callbacks = %+v", snapshot.Callbacks)
	}
	if len(snapshot.Apis) != 2 || snapshot.Apis[0].Tag != "CMC-FNG" || len(snapshot.Apis[1].Parameters) != 2 {
		t.Fatalf("apis = %+v, se esperaban 2 ordenadas por tag", snapshot.Apis)
	}
	series, free := snapshot.Apis[1].Parameters[0], snapshot.Apis[1].Parameters[1]
	if series.Options != "STATIC" || !slices.Equal(series.Allowed, []string{"WALCL", "UNRATE"}) || free.Options != "FREE" || free.Allowed == nil {
		t.Errorf("parametros de FRED = %+v", snapshot.Apis[1].Parameters)
	}
	// Los callbacks no se recortan: no deben comerse el espacio del resto del snapshot
	callbacksJSON, _ := json.Marshal(snapshot.Callbacks)
	if len(callbacksJSON) > agents.SnapshotMaxBytes/5 {
		t.Errorf("los callbacks ocupan %d bytes", len(callbacksJSON))
	}

	encoded, _ := json.Marshal(snapshot)
	if strings.Contains(string(encoded), "@version") {
		t.Error("el snapshot lleva el pine de los triggers")
	}

	if len(snapshot.Signals) != 1 || snapshot.Signals[0].Value == nil || *snapshot.Signals[0].Value != 22.5 {
		t.Errorf("signals = %+v", snapshot.Signals)
	}
	if len(snapshot.Performance) != 1 || snapshot.Performance[0].Opportunities.Finished != 2 {
		t.Errorf("performance = %+v", snapshot.Performance)
	}
	if len(snapshot.History.Runs) != 1 || snapshot.History.Runs[0].Reviews[0].Comment != "ya existe" || snapshot.History.Theses[0].Origin != "AGENT" {
		t.Errorf("history = %+v", snapshot.History)
	}

	// Cada resumen se pide con su ventana
	want := map[string]int{
		"/list/agent_signals":     agents.SnapshotSignalsDays,
		"/list/agent_performance": agents.SnapshotPerformanceDays,
		"/list/agent_history":     agents.SnapshotHistoryDays,
	}
	for path, days := range want {
		if daysByPath[path] != fmt.Sprint(days) {
			t.Errorf("%s days = %q, se esperaba %d", path, daysByPath[path], days)
		}
	}
}

func TestBuildSnapshotFails(t *testing.T) {
	t.Parallel()

	// Si c-trd rechaza un resumen (ej: el usuario no tiene el privilegio) el snapshot no se arma
	client, _ := snapshotServer(t, "/list/agent_history")
	_, err := agents.BuildSnapshot(context.Background(), client, snapshotTime)
	testutil.RequireTrackingCode(t, err, "AGCLIE005")
}

// bigSnapshot snapshot con n elementos en cada parte recortable, cada uno de ~pad bytes
func bigSnapshot(n int, pad int) agents.Snapshot {
	text := strings.Repeat("x", pad)
	value := 1.0
	snapshot := agents.Snapshot{Truncated: []string{}}
	for i := range n {
		signal := models.AgentSignalSummary{IDCondition: fmt.Sprint(i), TagCondition: text}
		// Las pares sin valor: son las primeras en salir
		if i%2 == 1 {
			signal.Value = &value
		}
		snapshot.Signals = append(snapshot.Signals, signal)
		snapshot.Performance = append(snapshot.Performance, models.AgentTriggerPerformance{IDTrigger: fmt.Sprint(i), TagTrigger: text})
		snapshot.History.Theses = append(snapshot.History.Theses, models.AgentHistoryThesis{ID: fmt.Sprint(i), Thesis: text})
		snapshot.History.Runs = append(snapshot.History.Runs, models.AgentHistoryRun{ID: fmt.Sprint(i), Error: &text})
		snapshot.History.Proposals = append(snapshot.History.Proposals, models.AgentHistoryProposal{ID: fmt.Sprint(i), Title: text})
	}
	return snapshot
}

func snapshotBytes(t *testing.T, snapshot agents.Snapshot) int {
	t.Helper()
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return len(encoded)
}

func TestTrimSnapshotFits(t *testing.T) {
	t.Parallel()

	snapshot := agents.TrimSnapshot(bigSnapshot(5, 10), agents.SnapshotMaxBytes)

	if len(snapshot.Truncated) != 0 || len(snapshot.Signals) != 5 || len(snapshot.History.Runs) != 5 {
		t.Errorf("truncated = %v signals = %d runs = %d, no se esperaba recorte", snapshot.Truncated, len(snapshot.Signals), len(snapshot.History.Runs))
	}
	// Las señales con valor van primero
	if snapshot.Signals[0].Value == nil || snapshot.Signals[4].Value != nil {
		t.Errorf("orden de las señales: primera con valor = %v, ultima sin valor = %v", snapshot.Signals[0].Value != nil, snapshot.Signals[4].Value == nil)
	}
}

func TestTrimSnapshotCaps(t *testing.T) {
	t.Parallel()

	// 200 elementos pequeños: caben en bytes pero pasan los topes por parte
	snapshot := agents.TrimSnapshot(bigSnapshot(200, 1), 10_000_000)

	if len(snapshot.Signals) != 150 || len(snapshot.Performance) != 100 || len(snapshot.History.Theses) != 60 || len(snapshot.History.Runs) != 60 || len(snapshot.History.Proposals) != 60 {
		t.Errorf("topes: signals %d performance %d theses %d runs %d proposals %d", len(snapshot.Signals), len(snapshot.Performance),
			len(snapshot.History.Theses), len(snapshot.History.Runs), len(snapshot.History.Proposals))
	}
	want := []string{agents.SnapshotPartHistoryProposals, agents.SnapshotPartHistoryRuns, agents.SnapshotPartHistoryTheses, agents.SnapshotPartPerformance, agents.SnapshotPartSignals}
	if !slices.Equal(snapshot.Truncated, want) {
		t.Errorf("truncated = %v, se esperaba %v", snapshot.Truncated, want)
	}
	// Se quitan las del final: las mas recientes (primeras) se conservan
	if snapshot.History.Runs[0].ID != "0" || snapshot.History.Runs[59].ID != "59" {
		t.Errorf("corridas conservadas %s..%s, se esperaban 0..59", snapshot.History.Runs[0].ID, snapshot.History.Runs[59].ID)
	}
}

func TestTrimSnapshotBudgetOrder(t *testing.T) {
	t.Parallel()

	// El limite es el tamaño exacto del snapshot con corridas y tesis en su minimo (10) y 35 señales (las 20 con valor
	// primero): el recorte debe quitar en ese orden y dejar completos el rendimiento y las propuestas
	reference := bigSnapshot(40, 1000)
	slices.SortStableFunc(reference.Signals, func(a, b models.AgentSignalSummary) int {
		if (a.Value != nil) == (b.Value != nil) {
			return 0
		}
		if a.Value != nil {
			return -1
		}
		return 1
	})
	reference.Signals = reference.Signals[:35]
	reference.History.Runs = reference.History.Runs[:10]
	reference.History.Theses = reference.History.Theses[:10]
	reference.Truncated = []string{agents.SnapshotPartHistoryRuns, agents.SnapshotPartHistoryTheses, agents.SnapshotPartSignals}
	budget := snapshotBytes(t, reference)

	snapshot := agents.TrimSnapshot(bigSnapshot(40, 1000), budget)

	if size := snapshotBytes(t, snapshot); size > budget {
		t.Fatalf("tamaño = %d, se esperaba <= %d", size, budget)
	}
	if len(snapshot.History.Runs) != 10 || len(snapshot.History.Theses) != 10 {
		t.Errorf("corridas = %d tesis = %d, se esperaba el minimo (10) antes de tocar las señales", len(snapshot.History.Runs), len(snapshot.History.Theses))
	}
	if len(snapshot.Signals) != 35 {
		t.Errorf("señales = %d, se esperaban 35 (recorte parcial)", len(snapshot.Signals))
	}
	for _, signal := range snapshot.Signals[:20] {
		if signal.Value == nil {
			t.Fatalf("se quito una señal con valor antes que las que no tienen")
		}
	}
	if len(snapshot.Performance) != 40 || len(snapshot.History.Proposals) != 40 {
		t.Errorf("rendimiento = %d propuestas = %d, no se debian recortar", len(snapshot.Performance), len(snapshot.History.Proposals))
	}
	if slices.Contains(snapshot.Truncated, agents.SnapshotPartOverBudget) || !slices.Contains(snapshot.Truncated, agents.SnapshotPartSignals) {
		t.Errorf("truncated = %v", snapshot.Truncated)
	}
}

func TestTrimSnapshotOverBudget(t *testing.T) {
	t.Parallel()

	// Ni con todo en su minimo cabe: queda marcado overBudget y se conservan los minimos
	snapshot := agents.TrimSnapshot(bigSnapshot(40, 1000), 1_000)

	if !slices.Contains(snapshot.Truncated, agents.SnapshotPartOverBudget) {
		t.Errorf("truncated = %v, se esperaba overBudget", snapshot.Truncated)
	}
	if len(snapshot.Signals) != 30 || len(snapshot.Performance) != 20 || len(snapshot.History.Proposals) != 10 {
		t.Errorf("minimos: signals %d performance %d proposals %d", len(snapshot.Signals), len(snapshot.Performance), len(snapshot.History.Proposals))
	}
}
