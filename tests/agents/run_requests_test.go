package agents_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"c_trd/agents"
	cmm "c_trd/common"
	fv "c_trd/format_validates"
	"c_trd/models"
	"c_trd/tests/testutil"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

// requestsCtrd c-trd falso de las corridas a demanda: entrega request en el claim, guarda los cierres y delega el resto
// (snapshot, tesis y propuestas de la empresa) en companyCtrd
type requestsCtrd struct {
	mu         sync.Mutex
	request    *models.AgentRunRequestsModelType
	finishes   []fv.FinishAgentRunRequestFormat
	calls      []string
	failFinish bool
	company    companyCtrd
}

func (f *requestsCtrd) handler(t *testing.T) http.Handler {
	company := f.company.handler(t)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route := r.Method + " " + r.URL.Path
		f.mu.Lock()
		f.calls = append(f.calls, route)
		f.mu.Unlock()

		switch route {
		case "POST /operation/agent/claim_run_request":
			respond(w, "SUCCESS", map[string]any{"request": f.request})
		case "PUT /operation/agent/finish_run_request":
			// Pasa por el format validate real: el body del runner debe ser el que acepta la ruta
			fv.FinishAgentRunRequestFormatValidate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				payload, err := cmm.GetFromRequestContext[*fv.FinishAgentRunRequestFormat](r, "payload")
				testutil.RequireEmptyError(t, err)
				f.mu.Lock()
				f.finishes = append(f.finishes, *payload)
				f.mu.Unlock()
				if f.failFinish {
					w.WriteHeader(http.StatusBadRequest)
					json.NewEncoder(w).Encode(map[string]any{"status": "FAIL", "message": "ya cerrada", "tracking": "DVOPR123"})
					return
				}
				respond(w, "SUCCESS", map[string]any{"idRequest": payload.IdRequest})
			})).ServeHTTP(w, r)
		case "POST /operation/agent/start_run":
			respond(w, "SUCCESS", map[string]any{"runs": []any{}})
		case "GET /list/agent_judge_queue":
			respond(w, "SUCCESS", map[string]any{"items": []any{}})
		default:
			company.ServeHTTP(w, r)
		}
	})
}

func (f *requestsCtrd) called(route string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, call := range f.calls {
		if call == route {
			return true
		}
	}
	return false
}

// newRequestRunner runner de corridas a demanda con la empresa de newCompany apuntando al c-trd falso
func newRequestRunner(t *testing.T, fake *requestsCtrd, tagFlow string) (*agents.RequestRunner, *companyLLM) {
	t.Helper()
	if tagFlow != "" {
		fake.request = &models.AgentRunRequestsModelType{ID: primitive.NewObjectID(), TagFlow: tagFlow, TagStatus: cmm.AgentRequestStatusRunning.Tag}
	}
	server := httptest.NewServer(fake.handler(t))
	t.Cleanup(server.Close)

	company, llm, _ := newCompany(t, &companyCtrd{})
	client := agents.NewCtrdClient(server.URL)
	company.Client = client
	runner := &agents.Runner{Client: client, LLM: llm, MaxAttempts: 1}
	return &agents.RequestRunner{Client: client, Company: company, Runner: runner}, llm
}

func TestRequestRunnerPoll(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		tagFlow      string
		ceoFails     bool
		failFinish   bool
		wantFound    bool
		wantStatus   string
		wantTracking string
		wantError    string
		wantRoutes   []string
	}{
		{name: "sin pendientes", wantFound: false},
		{
			name: "empresa terminada", tagFlow: cmm.AgentRequestFlowCompany.Tag, wantFound: true, wantStatus: cmm.AgentRequestStatusDone.Tag,
			wantRoutes: []string{"POST /operation/create/agent_company_run"},
		},
		{
			name: "empresa fallida", tagFlow: cmm.AgentRequestFlowCompany.Tag, ceoFails: true, wantFound: true,
			wantStatus: cmm.AgentRequestStatusFailed.Tag, wantTracking: "AGREQE002", wantError: "CEO: Claude no respondio",
		},
		{
			name: "agentes de las tesis y juez", tagFlow: cmm.AgentRequestFlowAgents.Tag, wantFound: true, wantStatus: cmm.AgentRequestStatusDone.Tag,
			wantRoutes: []string{"POST /operation/agent/start_run", "GET /list/agent_judge_queue"},
		},
		{
			name: "flujo desconocido", tagFlow: "REQUEST-FLOW-CTO", wantFound: true,
			wantStatus: cmm.AgentRequestStatusFailed.Tag, wantTracking: "AGREQE001", wantError: "REQUEST-FLOW-CTO",
		},
		{
			name: "c-trd no la cierra", tagFlow: cmm.AgentRequestFlowAgents.Tag, failFinish: true, wantFound: true,
			wantStatus: cmm.AgentRequestStatusDone.Tag, wantTracking: "AGCLIE005",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fake := &requestsCtrd{failFinish: tt.failFinish}
			requests, llm := newRequestRunner(t, fake, tt.tagFlow)
			if tt.ceoFails {
				llm.responses[agents.RoleCeo] = nil
			}

			found, err := requests.Poll(context.Background())
			if found != tt.wantFound {
				t.Fatalf("found = %v, se esperaba %v", found, tt.wantFound)
			}
			if tt.wantTracking == "" {
				testutil.RequireEmptyError(t, err)
			} else {
				testutil.RequireTrackingCode(t, err, tt.wantTracking)
			}

			if !tt.wantFound {
				if len(fake.finishes) != 0 || len(llm.inputs) != 0 {
					t.Errorf("sin pedido no se cierra nada ni se llama a Claude: cierres %d, llamadas %v", len(fake.finishes), llm.roles())
				}
				return
			}
			if len(fake.finishes) != 1 {
				t.Fatalf("cierres = %d, se esperaba 1", len(fake.finishes))
			}
			finish := fake.finishes[0]
			if finish.IdRequest != fake.request.ID.Hex() || finish.TagStatus != tt.wantStatus {
				t.Errorf("cierre = %+v, se esperaba %s de %s", finish, tt.wantStatus, fake.request.ID.Hex())
			}
			if !strings.Contains(finish.Error, tt.wantError) || (tt.wantError == "") != (finish.Error == "") {
				t.Errorf("error del cierre = %q, se esperaba que contenga %q", finish.Error, tt.wantError)
			}
			for _, route := range tt.wantRoutes {
				if !fake.called(route) {
					t.Errorf("no se llamo %s (llamadas: %v)", route, fake.calls)
				}
			}
		})
	}
}
