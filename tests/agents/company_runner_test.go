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
	fv "c_trd/format_validates"
	"c_trd/models"
	"c_trd/tests/testutil"
)

// companyCtrd c-trd falso para la empresa: sirve el snapshot de companySnapshot y guarda lo que se crea
type companyCtrd struct {
	mu           sync.Mutex
	theses       []map[string]any
	proposals    []map[string]any
	runs         []agents.CompanyRunRequest
	rejectThesis bool
	failPath     string
	// Instrucciones pendientes del super usuario que se sirven en el historial
	instructions []models.AgentHistoryInstruction
}

func (f *companyCtrd) handler(t *testing.T) http.Handler {
	snapshot := companySnapshot()
	now := time.Now().UTC()
	for i := range snapshot.History.Theses {
		snapshot.History.Theses[i].CreatedDate = now.AddDate(0, 0, -1)
	}
	if f.instructions != nil {
		snapshot.History.Instructions = f.instructions
	}

	lists := map[string]map[string]any{
		"/list/assets": {"page": 2, "assets": []map[string]any{
			{"id": fakeIDAsset, "tag": "BTC", "name": "Bitcoin"}, {"id": fakeIDApi, "tag": "AMZN", "name": "Amazon"},
		}},
		"/list/conditions": {"page": 2, "conditions": []map[string]any{
			{"id": idFngActive, "tag": "FNG-BELOW-40", "callbackFunction": "FearAndGreedBelow", "tagStatus": cmm.GenericStatusActive.Tag},
			{"id": idFngInactive, "tag": "FEAR_AND_GREED_ABOVE_75", "callbackFunction": "FearAndGreedAbove", "tagStatus": cmm.GenericStatusInactive.Tag},
		}},
		"/list/triggers":          {"page": 1, "triggers": []map[string]any{{"id": fakeIDTrigger, "tag": "BTC-RSI", "tagAsset": "BTC", "tagAction": cmm.ActionTagAccumulation}}},
		"/list/apis":              {"page": 0, "apis": []map[string]any{}},
		"/list/agent_signals":     {"signals": snapshot.Signals},
		"/list/agent_performance": {"performance": snapshot.Performance},
		"/list/agent_history":     {"history": snapshot.History},
		"/list/catalogs":          {"catalogs": []map[string]any{{"id": fakeIDAction, "tag": cmm.ActionTagAccumulation, "name": "Acumulacion"}}},
	}
	fail := func(w http.ResponseWriter, tracking string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]any{"status": "FAIL", "message": "rechazado", "tracking": tracking})
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.URL.Path == f.failPath {
			fail(w, "DVTEST001")
			return
		}
		if data, ok := lists[r.URL.Path]; ok && r.Method == http.MethodGet {
			respond(w, "SUCCESS", data)
			return
		}

		switch r.Method + " " + r.URL.Path {
		case "POST /operation/create/agent_thesis":
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			f.theses = append(f.theses, body)
			if f.rejectThesis {
				fail(w, "DVOPR093")
				return
			}
			respond(w, "SUCCESS", map[string]any{"idThesis": fakeIDThesis})
		case "POST /operation/create/agent_proposal":
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			f.proposals = append(f.proposals, body)
			respond(w, "SUCCESS", map[string]any{"idProposal": fakeIDRun})
		case "POST /operation/create/agent_company_run":
			// Pasa por el format validate real: el body del runner debe ser el que acepta la ruta
			fv.CreateAgentCompanyRunFormatValidate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				payload, err := cmm.GetFromRequestContext[*fv.CreateAgentCompanyRunFormat](r, "payload")
				testutil.RequireEmptyError(t, err)
				encoded, _ := json.Marshal(payload)
				var run agents.CompanyRunRequest
				if err := json.Unmarshal(encoded, &run); err != nil {
					t.Errorf("corrida de la empresa: %v", err)
				}
				f.runs = append(f.runs, run)
				respond(w, "SUCCESS", map[string]any{"idCompanyRun": fakeIDRun})
			})).ServeHTTP(w, r)
		default:
			t.Errorf("ruta inesperada %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})
}

// companyLLM responde por rol (el de la entrada; sin rol es el CEO) la siguiente salida de su lista. Un rol sin
// respuestas simula que Claude no respondio
type companyLLM struct {
	mu        sync.Mutex
	responses map[string][]string
	inputs    map[string][]string
}

func (l *companyLLM) Complete(ctx context.Context, systemPrompt string, input string) (string, *cmm.ErrorHandler) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var header struct {
		Role string `json:"role"`
	}
	if err := json.Unmarshal([]byte(input), &header); err != nil {
		return "", cmm.NewErrorHandler(err, "entrada invalida", cmm.LevelFatal, "AGTEST004")
	}
	role := header.Role
	if role == "" {
		role = agents.RoleCeo
	}
	l.inputs[role] = append(l.inputs[role], input)
	if len(l.responses[role]) == 0 {
		return "", cmm.NewErrorHandler(fmt.Errorf("usage limit"), "Se acabo el uso del plan", cmm.LevelFatal, "AGTEST005")
	}
	next := l.responses[role][0]
	l.responses[role] = l.responses[role][1:]
	return next, cmm.NewEmptyErrorHandler()
}

func (l *companyLLM) roles() []string {
	roles := []string{}
	for role := range l.inputs {
		roles = append(roles, role)
	}
	slices.Sort(roles)
	return roles
}

func toJSON(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return string(encoded)
}

// companyCeoJSON salida del CEO para las ideas de newCompany: una tesis, un ajuste y lo demas descartado
func companyCeoJSON(t *testing.T, memo string) string {
	t.Helper()
	out := validCeoOutput()
	out.Memo = memo
	out.Proposals[0].SourceIdeas = []string{"MACROECONOMIST-3"}
	return toJSON(t, out)
}

const companyMemo = "Semana de miedo extremo con la FED en pausa. Encolada una tesis de BTC y propuesto un ajuste."

// newCompany empresa con salidas validas de todos los roles: el macroeconomista trae las ideas, los otros ninguna
func newCompany(t *testing.T, fake *companyCtrd) (*agents.Company, *companyLLM, *companyLLM) {
	t.Helper()
	server := httptest.NewServer(fake.handler(t))
	t.Cleanup(server.Close)

	analyst := func(role string, ideas []agents.AnalystIdea) []string {
		return []string{toJSON(t, agents.AnalystOutput{Role: role, Summary: "Sin cambios de regimen", Ideas: ideas})}
	}
	llm := &companyLLM{inputs: map[string][]string{}, responses: map[string][]string{
		agents.RoleFinancialAnalyst: analyst(agents.RoleFinancialAnalyst, []agents.AnalystIdea{}),
		agents.RoleCeo:              {companyCeoJSON(t, companyMemo)},
	}}
	web := &companyLLM{inputs: map[string][]string{}, responses: map[string][]string{
		agents.RoleMacroeconomist: analyst(agents.RoleMacroeconomist, validIdeas()[:3]),
		agents.RoleTrendAnalyst:   analyst(agents.RoleTrendAnalyst, []agents.AnalystIdea{}),
	}}
	return &agents.Company{Client: agents.NewCtrdClient(server.URL), LLM: llm, WebLLM: web, MaxAttempts: 3}, llm, web
}

// requireRun la unica corrida registrada, con el status esperado
func requireRun(t *testing.T, fake *companyCtrd, status cmm.CatalogStatus) agents.CompanyRunRequest {
	t.Helper()
	if len(fake.runs) != 1 {
		t.Fatalf("corridas registradas = %d, se esperaba 1", len(fake.runs))
	}
	if fake.runs[0].TagStatus != status.Tag {
		t.Fatalf("status = %s, se esperaba %s (errores: %v)", fake.runs[0].TagStatus, status.Tag, fake.runs[0].Errors)
	}
	return fake.runs[0]
}

func companySteps(run agents.CompanyRunRequest) []string {
	steps := []string{}
	for _, step := range run.Steps {
		steps = append(steps, fmt.Sprintf("%s#%d:%t", step.Agent, step.Attempt, len(step.Problems) == 0))
	}
	return steps
}

func TestRunCompanySuccess(t *testing.T) {
	t.Parallel()

	fake := &companyCtrd{}
	company, llm, web := newCompany(t, fake)
	_, err := company.RunCompany(context.Background())
	testutil.RequireEmptyError(t, err)

	run := requireRun(t, fake, cmm.AgentRunStatusSuccess)
	if run.Memo != companyMemo || len(run.Ideas) != 3 || len(run.Discarded) != 1 || len(run.Errors) != 0 || run.StartedAt.IsZero() {
		t.Errorf("corrida = %+v", run)
	}
	if !slices.Equal(run.Theses, []string{fakeIDThesis}) || !slices.Equal(run.Proposals, []string{fakeIDRun}) {
		t.Errorf("tesis = %v, propuestas = %v", run.Theses, run.Proposals)
	}
	want := []string{"MACROECONOMIST#1:true", "TREND_ANALYST#1:true", "FINANCIAL_ANALYST#1:true", "CEO#1:true"}
	if got := companySteps(run); !slices.Equal(got, want) {
		t.Errorf("pasos = %v, se esperaba %v", got, want)
	}

	// Los tags del CEO se envian como ids, con el razonamiento y el rol que la propuso
	thesis := fake.theses[0]
	if thesis["idAsset"] != fakeIDAsset || thesis["idAction"] != fakeIDAction || thesis["proposedBy"] != agents.RoleMacroeconomist || thesis["rationale"] == "" {
		t.Errorf("tesis = %v", thesis)
	}
	proposal := fake.proposals[0]
	if proposal["idCondition"] != idFngActive || proposal["tagType"] != cmm.AgentProposalTypeConditionAdjust.Tag {
		t.Errorf("propuesta = %v", proposal)
	}
	if _, has := proposal["sourceIdeas"]; has {
		t.Errorf("la propuesta se envio con sourceIdeas")
	}

	// Solo macro y tendencias usan el LLM con WebSearch
	if got := web.roles(); !slices.Equal(got, []string{agents.RoleMacroeconomist, agents.RoleTrendAnalyst}) {
		t.Errorf("roles con web = %v", got)
	}
	if got := llm.roles(); !slices.Equal(got, []string{agents.RoleCeo, agents.RoleFinancialAnalyst}) {
		t.Errorf("roles sin web = %v", got)
	}
}

// TestRunCompanyReclassifiesAction: el CEO usa una accion que no esta en el catalogo; se le devuelve y la clasifica en
// una existente, asi la tesis se crea en vez de perderse
func TestRunCompanyReclassifiesAction(t *testing.T) {
	t.Parallel()

	fake := &companyCtrd{}
	company, llm, _ := newCompany(t, fake)
	valid := companyCeoJSON(t, companyMemo)
	wrong := strings.Replace(valid, `"tagAction":"`+cmm.ActionTagAccumulation+`"`, `"tagAction":"`+cmm.ActionTagBuy+`"`, 1)
	if wrong == valid {
		t.Fatal("la salida del CEO no tiene la accion a reemplazar")
	}
	llm.responses[agents.RoleCeo] = []string{wrong, valid}

	_, err := company.RunCompany(context.Background())
	testutil.RequireEmptyError(t, err)

	run := requireRun(t, fake, cmm.AgentRunStatusSuccess)
	if len(run.Errors) != 0 || len(fake.theses) != 1 || fake.theses[0]["idAction"] != fakeIDAction {
		t.Errorf("errores = %v, tesis = %v", run.Errors, fake.theses)
	}
	if steps := companySteps(run); !slices.Contains(steps, "CEO#1:false") || !slices.Contains(steps, "CEO#2:true") {
		t.Errorf("pasos = %v", steps)
	}
}

// TestRunCompanyCorrection: el financiero responde sin JSON y el CEO pone un enlace en el memo; ambos corrigen
func TestRunCompanyCorrection(t *testing.T) {
	t.Parallel()

	fake := &companyCtrd{}
	company, llm, _ := newCompany(t, fake)
	llm.responses[agents.RoleFinancialAnalyst] = append([]string{"no tengo json"}, llm.responses[agents.RoleFinancialAnalyst]...)
	llm.responses[agents.RoleCeo] = []string{companyCeoJSON(t, companyMemo+" Mas en https://example.com"), companyCeoJSON(t, companyMemo)}

	_, err := company.RunCompany(context.Background())
	testutil.RequireEmptyError(t, err)

	run := requireRun(t, fake, cmm.AgentRunStatusSuccess)
	want := []string{"MACROECONOMIST#1:true", "TREND_ANALYST#1:true", "FINANCIAL_ANALYST#1:false", "FINANCIAL_ANALYST#2:true", "CEO#1:false", "CEO#2:true"}
	if got := companySteps(run); !slices.Equal(got, want) {
		t.Errorf("pasos = %v, se esperaba %v", got, want)
	}
	if strings.Contains(llm.inputs[agents.RoleCeo][0], "previousAttempt") || !strings.Contains(llm.inputs[agents.RoleCeo][1], "memo: no puede llevar enlaces") {
		t.Errorf("el segundo intento del CEO no trae los problemas del primero")
	}
	if len(fake.theses) != 1 || run.Memo != companyMemo {
		t.Errorf("tesis creadas = %d, memo = %q", len(fake.theses), run.Memo)
	}
}

// TestRunCompanyAnalystFails: un analista que no corrige y otro sin respuesta de Claude quedan fuera del CEO
func TestRunCompanyAnalystFails(t *testing.T) {
	t.Parallel()

	fake := &companyCtrd{}
	company, llm, web := newCompany(t, fake)
	web.responses[agents.RoleTrendAnalyst] = []string{"nada", "nada", "nada"}
	llm.responses[agents.RoleFinancialAnalyst] = nil

	_, err := company.RunCompany(context.Background())
	testutil.RequireEmptyError(t, err)

	run := requireRun(t, fake, cmm.AgentRunStatusSuccess)
	if len(run.Errors) != 2 || !strings.Contains(run.Errors[0], agents.RoleTrendAnalyst) || !strings.Contains(run.Errors[1], agents.RoleFinancialAnalyst) {
		t.Errorf("errores = %v", run.Errors)
	}
	// Sin respuesta de Claude no se reintenta
	if got := len(llm.inputs[agents.RoleFinancialAnalyst]); got != 1 {
		t.Errorf("llamadas al financiero = %d, se esperaba 1", got)
	}

	var input agents.CeoInput
	if err := json.Unmarshal([]byte(llm.inputs[agents.RoleCeo][0]), &input); err != nil {
		t.Fatalf("entrada del CEO: %v", err)
	}
	if len(input.Analysts) != 1 || input.Analysts[0].Role != agents.RoleMacroeconomist {
		t.Errorf("analistas que recibio el CEO = %+v", input.Analysts)
	}
}

// TestRunCompanyFailed: sin uso del plan (o sin CEO) la corrida queda fallida, sin memo y sin crear nada
func TestRunCompanyFailed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		edit      func(llm *companyLLM, web *companyLLM)
		wantSteps int
		wantError string
	}{
		{"uso agotado desde el inicio", func(llm, web *companyLLM) { llm.responses = nil; web.responses = nil }, 3, "Ningun analista"},
		{"uso agotado en el CEO", func(llm, web *companyLLM) { llm.responses[agents.RoleCeo] = nil }, 4, "CEO: Claude no respondio"},
		{"CEO sin salida valida", func(llm, web *companyLLM) { llm.responses[agents.RoleCeo] = []string{"a", "b", "c"} }, 6, "CEO sin salida valida"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fake := &companyCtrd{}
			company, llm, web := newCompany(t, fake)
			tt.edit(llm, web)

			_, err := company.RunCompany(context.Background())
			testutil.RequireEmptyError(t, err)

			run := requireRun(t, fake, cmm.AgentRunStatusFailed)
			if run.Memo != "" || len(fake.theses) != 0 || len(fake.proposals) != 0 {
				t.Errorf("una corrida fallida creo algo: %+v", run)
			}
			if len(run.Steps) != tt.wantSteps || !strings.Contains(run.Errors[len(run.Errors)-1], tt.wantError) {
				t.Errorf("pasos = %v, errores = %v", companySteps(run), run.Errors)
			}
		})
	}
}

func TestRunCompanyDryRun(t *testing.T) {
	t.Parallel()

	fake := &companyCtrd{}
	company, _, _ := newCompany(t, fake)
	company.DryRun = true

	result, err := company.RunCompany(context.Background())
	testutil.RequireEmptyError(t, err)
	if len(fake.theses) != 0 || len(fake.proposals) != 0 || len(fake.runs) != 0 {
		t.Errorf("el dry run creo %d tesis, %d propuestas y %d corridas", len(fake.theses), len(fake.proposals), len(fake.runs))
	}
	if result.Run.Memo != companyMemo || len(result.Ceo.Theses) != 1 || len(result.Ceo.Proposals) != 1 || len(result.Run.Steps) != 4 {
		t.Errorf("resultado = %+v", result)
	}
}

// TestRunCompanyRejectedThesis: lo que c-trd rechaza queda en los errores y el resto se crea
func TestRunCompanyRejectedThesis(t *testing.T) {
	t.Parallel()

	fake := &companyCtrd{rejectThesis: true}
	company, _, _ := newCompany(t, fake)
	_, err := company.RunCompany(context.Background())
	testutil.RequireEmptyError(t, err)

	run := requireRun(t, fake, cmm.AgentRunStatusSuccess)
	if len(run.Theses) != 0 || len(run.Proposals) != 1 || len(run.Errors) != 1 || !strings.Contains(run.Errors[0], "DVOPR093") {
		t.Errorf("tesis = %v, propuestas = %v, errores = %v", run.Theses, run.Proposals, run.Errors)
	}
}

func TestRunCompanyCtrdFails(t *testing.T) {
	t.Parallel()

	for _, path := range []string{"/list/agent_history", "/operation/create/agent_company_run"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			fake := &companyCtrd{failPath: path}
			company, _, _ := newCompany(t, fake)
			_, err := company.RunCompany(context.Background())
			testutil.RequireTrackingCode(t, err, "AGCLIE005")
		})
	}
}

// TestRunCompanyInstructions: la corrida informa las instrucciones pendientes que leyeron los agentes y les llegan en el
// snapshot
func TestRunCompanyInstructions(t *testing.T) {
	t.Parallel()

	instructions := []models.AgentHistoryInstruction{
		{ID: fakeIDThesis, Instruction: "Estudiar el oro como cobertura", CreatedDate: time.Now().UTC()},
		{ID: fakeIDTrigger, Instruction: "Revisar si el petroleo sigue en rango", CreatedDate: time.Now().UTC()},
	}
	fake := &companyCtrd{instructions: instructions}
	company, llm, _ := newCompany(t, fake)
	_, err := company.RunCompany(context.Background())
	testutil.RequireEmptyError(t, err)

	run := requireRun(t, fake, cmm.AgentRunStatusSuccess)
	if !slices.Equal(run.Instructions, []string{fakeIDThesis, fakeIDTrigger}) {
		t.Errorf("instrucciones = %v", run.Instructions)
	}
	if ceo := llm.inputs[agents.RoleCeo]; len(ceo) != 1 || !strings.Contains(ceo[0], "Estudiar el oro como cobertura") {
		t.Errorf("el CEO no recibio las instrucciones")
	}
}
