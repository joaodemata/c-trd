package format_validates_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	cmm "c_trd/common"
	fv "c_trd/format_validates"
	"c_trd/tests/testutil"
)

func TestListCallbacksFormatValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		query    string
		wantNext bool
	}{
		{"formato valido", "?responseFormat=" + cmm.ResponseFormatGoogleTrendsSeries, true},
		{"con numeros", "?responseFormat=FORMAT_2", true},
		{"sin query", "", false},
		{"vacio", "?responseFormat=", false},
		{"minusculas", "?responseFormat=google_trends_series", false},
		{"caracteres especiales", "?responseFormat=GOOGLE-TRENDS", false},
		{"demasiado largo", "?responseFormat=" + strings.Repeat("A", 65), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// El formato viene por query, el body se ignora
			req := httptest.NewRequest(http.MethodGet, "/list/callbacks"+tt.query, strings.NewReader(`{"responseFormat":"FROM_BODY"}`))
			rec := httptest.NewRecorder()
			spy := &testutil.NextSpy{}

			fv.ListCallbacksFormatValidate(spy).ServeHTTP(rec, req)

			if spy.Called != tt.wantNext {
				t.Fatalf("next llamado = %v, se esperaba %v (body: %s)", spy.Called, tt.wantNext, rec.Body.String())
			}

			if !tt.wantNext {
				if res := testutil.DecodeResponse(t, rec); res.Tracking != "CC003" {
					t.Errorf("tracking = %s, se esperaba CC003", res.Tracking)
				}
				return
			}

			payload, errCtx := cmm.GetFromRequestContext[*fv.ListCallbacksFormat](spy.Request, "payload")
			testutil.RequireEmptyError(t, errCtx)
			if want := strings.TrimPrefix(tt.query, "?responseFormat="); payload.ResponseFormat != want {
				t.Errorf("responseFormat = %q, want %q", payload.ResponseFormat, want)
			}
		})
	}
}

func TestListCatalogsFormatValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		query    string
		wantNext bool
	}{
		{"acciones", "?typeCatalog=" + cmm.CatalogTypeAction, true},
		{"temporalidades", "?typeCatalog=" + cmm.CatalogTypeCandleStick, true},
		{"sin query", "", false},
		{"vacio", "?typeCatalog=", false},
		{"minusculas", "?typeCatalog=type_action", false},
		{"caracteres especiales", "?typeCatalog=TYPE-ACTION", false},
		{"demasiado largo", "?typeCatalog=" + strings.Repeat("A", 65), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			req := httptest.NewRequest(http.MethodGet, "/list/catalogs"+tt.query, nil)
			rec := httptest.NewRecorder()
			spy := &testutil.NextSpy{}

			fv.ListCatalogsFormatValidate(spy).ServeHTTP(rec, req)

			if spy.Called != tt.wantNext {
				t.Fatalf("next llamado = %v, se esperaba %v (body: %s)", spy.Called, tt.wantNext, rec.Body.String())
			}

			if !tt.wantNext {
				if res := testutil.DecodeResponse(t, rec); res.Tracking != "CC003" {
					t.Errorf("tracking = %s, se esperaba CC003", res.Tracking)
				}
				return
			}

			payload, errCtx := cmm.GetFromRequestContext[*fv.ListCatalogsFormat](spy.Request, "payload")
			testutil.RequireEmptyError(t, errCtx)
			if want := strings.TrimPrefix(tt.query, "?typeCatalog="); payload.TypeCatalog != want {
				t.Errorf("typeCatalog = %q, want %q", payload.TypeCatalog, want)
			}
		})
	}
}

func TestListTriggersFormatValidate(t *testing.T) {
	t.Parallel()

	const root = "6adcd1882c3b99e2480bc973"

	tests := []struct {
		name     string
		query    string
		wantNext bool
		want     fv.ListTriggersFormat
	}{
		{"sin filtros", "", true, fv.ListTriggersFormat{}},
		{"versiones de un trigger", "?showReferences=true&idReferenceRoot=" + root, true, fv.ListTriggersFormat{ShowReferences: true, IdReferenceRoot: root}},
		{"idReferenceRoot vacio", "?idReferenceRoot=", true, fv.ListTriggersFormat{}},
		{"idReferenceRoot invalido", "?idReferenceRoot=no-es-un-id", false, fv.ListTriggersFormat{}},
		{"idReferenceRoot corto", "?idReferenceRoot=6adcd188", false, fv.ListTriggersFormat{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			req := httptest.NewRequest(http.MethodGet, "/list/triggers"+tt.query, nil)
			rec := httptest.NewRecorder()
			spy := &testutil.NextSpy{}

			fv.ListTriggersFormatValidate(spy).ServeHTTP(rec, req)

			if spy.Called != tt.wantNext {
				t.Fatalf("next llamado = %v, se esperaba %v (body: %s)", spy.Called, tt.wantNext, rec.Body.String())
			}

			if !tt.wantNext {
				if res := testutil.DecodeResponse(t, rec); res.Tracking != "CC003" {
					t.Errorf("tracking = %s, se esperaba CC003", res.Tracking)
				}
				return
			}

			// Se inyecta en "filters" porque "payload" lo ocupa la paginacion
			filters, errCtx := cmm.GetFromRequestContext[*fv.ListTriggersFormat](spy.Request, "filters")
			testutil.RequireEmptyError(t, errCtx)
			if *filters != tt.want {
				t.Errorf("filters = %+v, want %+v", *filters, tt.want)
			}
		})
	}
}

func TestListConditionsFormatValidate(t *testing.T) {
	t.Parallel()

	const idStatus = "6a8423ce9687e916f29f233a"

	tests := []struct {
		name     string
		query    string
		wantNext bool
		want     fv.ListConditionsFormat
	}{
		{"sin filtros", "", true, fv.ListConditionsFormat{}},
		{"por idStatus", "?idStatus=" + idStatus, true, fv.ListConditionsFormat{IdStatus: idStatus}},
		{"por tagStatus", "?tagStatus=" + cmm.GenericStatusPendingForApprove.Tag, true, fv.ListConditionsFormat{TagStatus: cmm.GenericStatusPendingForApprove.Tag}},
		{"idStatus invalido", "?idStatus=no-es-un-id", false, fv.ListConditionsFormat{}},
		{"ambos filtros", "?idStatus=" + idStatus + "&tagStatus=STATUS-ACTIVE", false, fv.ListConditionsFormat{}},
		{"tagStatus demasiado largo", "?tagStatus=" + strings.Repeat("A", 65), false, fv.ListConditionsFormat{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			req := httptest.NewRequest(http.MethodGet, "/list/conditions"+tt.query, nil)
			rec := httptest.NewRecorder()
			spy := &testutil.NextSpy{}

			fv.ListConditionsFormatValidate(spy).ServeHTTP(rec, req)

			if spy.Called != tt.wantNext {
				t.Fatalf("next llamado = %v, se esperaba %v (body: %s)", spy.Called, tt.wantNext, rec.Body.String())
			}

			if !tt.wantNext {
				if res := testutil.DecodeResponse(t, rec); res.Tracking != "CC003" {
					t.Errorf("tracking = %s, se esperaba CC003", res.Tracking)
				}
				return
			}

			filters, errCtx := cmm.GetFromRequestContext[*fv.ListConditionsFormat](spy.Request, "filters")
			testutil.RequireEmptyError(t, errCtx)
			if *filters != tt.want {
				t.Errorf("filters = %+v, want %+v", *filters, tt.want)
			}
		})
	}
}

func TestListPortfolioTransactionsFormatValidate(t *testing.T) {
	t.Parallel()

	const portfolio = "6adcd1882c3b99e2480bc973"
	const asset = "6adcd1882c3b99e2480bc974"

	tests := []struct {
		name     string
		query    string
		wantNext bool
		want     fv.ListPortfolioTransactionsFormat
	}{
		{"solo el portfolio", "?idPortfolio=" + portfolio, true, fv.ListPortfolioTransactionsFormat{IdPortfolio: portfolio}},
		{"con filtros", "?idPortfolio=" + portfolio + "&idAsset=" + asset + "&tagTypeTransaction=TRANSACTION-SELL", true,
			fv.ListPortfolioTransactionsFormat{IdPortfolio: portfolio, IdAsset: asset, TagTypeTransaction: "TRANSACTION-SELL"}},
		{"sin portfolio", "", false, fv.ListPortfolioTransactionsFormat{}},
		{"portfolio invalido", "?idPortfolio=no-es-un-id", false, fv.ListPortfolioTransactionsFormat{}},
		{"oportunidad invalida", "?idPortfolio=" + portfolio + "&idOpportunity=abc", false, fv.ListPortfolioTransactionsFormat{}},
		{"tipo desconocido", "?idPortfolio=" + portfolio + "&tagTypeTransaction=TRANSACTION-SWAP", false, fv.ListPortfolioTransactionsFormat{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			req := httptest.NewRequest(http.MethodGet, "/list/portfolio_transactions"+tt.query, nil)
			rec := httptest.NewRecorder()
			spy := &testutil.NextSpy{}

			fv.ListPortfolioTransactionsFormatValidate(spy).ServeHTTP(rec, req)

			if spy.Called != tt.wantNext {
				t.Fatalf("next llamado = %v, se esperaba %v (body: %s)", spy.Called, tt.wantNext, rec.Body.String())
			}

			if !tt.wantNext {
				if res := testutil.DecodeResponse(t, rec); res.Tracking != "CC003" {
					t.Errorf("tracking = %s, se esperaba CC003", res.Tracking)
				}
				return
			}

			// Se inyecta en "filters" porque "payload" lo ocupa la paginacion
			filters, errCtx := cmm.GetFromRequestContext[*fv.ListPortfolioTransactionsFormat](spy.Request, "filters")
			testutil.RequireEmptyError(t, errCtx)
			if *filters != tt.want {
				t.Errorf("filters = %+v, want %+v", *filters, tt.want)
			}
		})
	}
}

func TestPortfolioRoiFormatValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		query    string
		wantNext bool
	}{
		{"con portfolio", "?idPortfolio=6adcd1882c3b99e2480bc973", true},
		{"sin portfolio", "", false},
		{"portfolio invalido", "?idPortfolio=abc", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			req := httptest.NewRequest(http.MethodGet, "/list/portfolio_roi"+tt.query, nil)
			rec := httptest.NewRecorder()
			spy := &testutil.NextSpy{}

			fv.PortfolioRoiFormatValidate(spy).ServeHTTP(rec, req)

			if spy.Called != tt.wantNext {
				t.Fatalf("next llamado = %v, se esperaba %v (body: %s)", spy.Called, tt.wantNext, rec.Body.String())
			}
			if !tt.wantNext {
				if res := testutil.DecodeResponse(t, rec); res.Tracking != "CC003" {
					t.Errorf("tracking = %s, se esperaba CC003", res.Tracking)
				}
			}
		})
	}
}

func TestListUsersFormatValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		query    string
		wantNext bool
		want     string
	}{
		{"sin filtro", "", true, ""},
		{"vacio", "?tagPrivilege=", true, ""},
		{"super usuario", "?tagPrivilege=" + cmm.UserPrivilegeSuperUser.Tag, true, cmm.UserPrivilegeSuperUser.Tag},
		{"usuario generico", "?tagPrivilege=" + cmm.UserPrivilegeGenericUser.Tag, true, cmm.UserPrivilegeGenericUser.Tag},
		{"agente", "?tagPrivilege=" + cmm.UserPrivilegeAgent.Tag, true, cmm.UserPrivilegeAgent.Tag},
		{"minusculas", "?tagPrivilege=super_user", false, ""},
		{"privilegio inexistente", "?tagPrivilege=ADMIN", false, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			req := httptest.NewRequest(http.MethodGet, "/list/users"+tt.query, nil)
			rec := httptest.NewRecorder()
			spy := &testutil.NextSpy{}

			fv.ListUsersFormatValidate(spy).ServeHTTP(rec, req)

			if spy.Called != tt.wantNext {
				t.Fatalf("next llamado = %v, se esperaba %v (body: %s)", spy.Called, tt.wantNext, rec.Body.String())
			}

			if !tt.wantNext {
				if res := testutil.DecodeResponse(t, rec); res.Tracking != "CC003" {
					t.Errorf("tracking = %s, se esperaba CC003", res.Tracking)
				}
				return
			}

			filters, errCtx := cmm.GetFromRequestContext[*fv.ListUsersFormat](spy.Request, "filters")
			testutil.RequireEmptyError(t, errCtx)
			if filters.TagPrivilege != tt.want {
				t.Errorf("tagPrivilege = %q, want %q", filters.TagPrivilege, tt.want)
			}
		})
	}
}

func TestListAgentThesesAndProposalsFormatValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		middleware func(http.Handler) http.Handler
		query      string
		wantNext   bool
	}{
		{"tesis sin filtros", fv.ListAgentThesesFormatValidate, "", true},
		{"tesis del agente", fv.ListAgentThesesFormatValidate, "?tagTypePrivilege=AGENT", true},
		{"tesis del super usuario pendientes", fv.ListAgentThesesFormatValidate, "?tagTypePrivilege=SUPER_USER&tagStatus=THESIS-PENDING", true},
		{"tesis de usuario generico", fv.ListAgentThesesFormatValidate, "?tagTypePrivilege=GENERIC_USER", false},
		{"propuestas sin filtros", fv.ListAgentProposalsFormatValidate, "", true},
		{"propuestas pendientes de callback", fv.ListAgentProposalsFormatValidate, "?tagType=PROPOSAL-CALLBACK&tagStatus=PROPOSAL-PENDING", true},
		{"propuestas tipo desconocido", fv.ListAgentProposalsFormatValidate, "?tagType=CALLBACK", false},
		{"propuestas status desconocido", fv.ListAgentProposalsFormatValidate, "?tagStatus=PENDING", false},
		{"corridas de la empresa fallidas", fv.ListAgentCompanyRunsFormatValidate, "?tagStatus=RUN-FAILED", true},
		{"corridas de la empresa en ejecucion", fv.ListAgentCompanyRunsFormatValidate, "?tagStatus=RUN-RUNNING", false},
		{"instrucciones pendientes", fv.ListAgentInstructionsFormatValidate, "?tagStatus=INSTRUCTION-PENDING", true},
		{"instrucciones status desconocido", fv.ListAgentInstructionsFormatValidate, "?tagStatus=PENDING", false},
		{"corridas a demanda de la empresa fallidas", fv.ListAgentRunRequestsFormatValidate, "?tagFlow=REQUEST-FLOW-COMPANY&tagStatus=REQUEST-FAILED", true},
		{"corridas a demanda flujo desconocido", fv.ListAgentRunRequestsFormatValidate, "?tagFlow=AGENTS", false},
		{"corridas a demanda status desconocido", fv.ListAgentRunRequestsFormatValidate, "?tagStatus=RUN-FAILED", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			req := httptest.NewRequest(http.MethodGet, "/list"+tt.query, nil)
			rec := httptest.NewRecorder()
			spy := &testutil.NextSpy{}

			tt.middleware(spy).ServeHTTP(rec, req)

			if spy.Called != tt.wantNext {
				t.Fatalf("next llamado = %v, se esperaba %v (body: %s)", spy.Called, tt.wantNext, rec.Body.String())
			}
			if !tt.wantNext {
				if res := testutil.DecodeResponse(t, rec); res.Tracking != "CC003" {
					t.Errorf("tracking = %s, se esperaba CC003", res.Tracking)
				}
			}
		})
	}
}

func TestAgentSnapshotFormatValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		query    string
		wantNext bool
		wantDays int
	}{
		{"minimo", "?days=7", true, 7},
		{"historial", "?days=180", true, 180},
		{"maximo", "?days=365", true, 365},
		{"sin query", "", false, 0},
		{"menos de una semana", "?days=6", false, 0},
		{"mas de un año", "?days=366", false, 0},
		{"no numerico", "?days=abc", false, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			req := httptest.NewRequest(http.MethodGet, "/list/agent_signals"+tt.query, nil)
			rec := httptest.NewRecorder()
			spy := &testutil.NextSpy{}

			fv.AgentSnapshotFormatValidate(spy).ServeHTTP(rec, req)

			if spy.Called != tt.wantNext {
				t.Fatalf("next llamado = %v, se esperaba %v (body: %s)", spy.Called, tt.wantNext, rec.Body.String())
			}
			if !tt.wantNext {
				return
			}

			payload, errCtx := cmm.GetFromRequestContext[*fv.AgentSnapshotFormat](spy.Request, "payload")
			testutil.RequireEmptyError(t, errCtx)
			if payload.Days != tt.wantDays {
				t.Errorf("days = %d, se esperaba %d", payload.Days, tt.wantDays)
			}
		})
	}
}
