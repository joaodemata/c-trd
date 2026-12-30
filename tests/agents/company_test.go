package agents_test

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"c_trd/agents"
	cmm "c_trd/common"
	"c_trd/models"
	"c_trd/tests/testutil"
)

var companyNow = time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC)

// Ids fijos del snapshot de la empresa
const (
	idFngActive    = "6ae8fcecafd9306d1f1f3b67"
	idFngInactive  = "6ae0f23f6d93272f7afebe5c"
	idRejected     = "6ae0f2406d93272f7afebe60"
	idPendingRetir = "6ae0f2406d93272f7afebe61"
	idWebhookCond  = "6ae0f2406d93272f7afebe62"
	idThesisQueued = "6ae901f5afd9306d1f1f3b6b"
	idRunRejected  = "6aee5bf3afd9306d1f1f3b76"
	idProposalPend = "6b1c395929ca7bd57ec23e60"
)

// companySnapshot snapshot pequeño con lo que revisan las validaciones: assets, condiciones en varios estados, una
// tesis en cola, una propuesta pendiente y dos tesis del agente en la ventana del cupo
func companySnapshot() agents.Snapshot {
	value := 4.0
	pendingRetire := idPendingRetir
	comment := "Ya existe una condicion parecida"
	return agents.Snapshot{
		Truncated: []string{},
		Assets: []agents.SnapshotAsset{
			{Tag: "BTC", Name: "Bitcoin", TypeTag: "CRYPTO", TagStatus: cmm.GenericStatusActive.Tag},
			{Tag: "AMZN", Name: "Amazon.com Inc.", TypeTag: "STOCK", TagStatus: cmm.GenericStatusActive.Tag},
		},
		// Sin BUY: es una accion con sentido conocido, pero no esta en el catalogo
		Actions: []agents.SnapshotAction{
			{Tag: cmm.ActionTagAccumulation, Name: "Acumulacion", Direction: agents.SnapshotDirectionLong},
			{Tag: cmm.ActionTagShort, Name: "Corto", Direction: agents.SnapshotDirectionShort},
		},
		Conditions: []agents.SnapshotCondition{
			{ID: idFngActive, Tag: "FNG-BELOW-40", CallbackFunction: "FearAndGreedBelow", ParametersCallback: map[string]any{"threshold": 40}, TagStatus: cmm.GenericStatusActive.Tag},
			{ID: idFngInactive, Tag: "FEAR_AND_GREED_ABOVE_75", CallbackFunction: "FearAndGreedAbove", TagStatus: cmm.GenericStatusInactive.Tag},
			{ID: idRejected, Tag: "RECHAZADA", CallbackFunction: "FearAndGreedBelow", TagStatus: cmm.GenericStatusNotApproved.Tag},
			{ID: idPendingRetir, Tag: "OTHERS2_DOMINANCE_ABOVE_42", CallbackFunction: "Others2DominanceAbove", TagStatus: cmm.GenericStatusActive.Tag},
			{ID: idWebhookCond, Tag: "SPX-ABOVE-SMA200", IsWebhookOnly: true, TagStatus: cmm.GenericStatusActive.Tag},
		},
		Triggers: []agents.SnapshotTrigger{{ID: "6ae7c051e22731f520d66749", Tag: "BTC-RSI", TagAsset: "BTC", TagAction: cmm.ActionTagAccumulation}},
		Signals:  []models.AgentSignalSummary{{IDCondition: idFngActive, TagCondition: "FNG-BELOW-40", Value: &value}},
		Performance: []models.AgentTriggerPerformance{
			{IDTrigger: "6ae7c051e22731f520d66749", TagTrigger: "BTC-RSI", Versions: 2},
		},
		History: models.AgentHistory{
			Theses: []models.AgentHistoryThesis{
				{ID: idThesisQueued, TagAsset: "AMZN", TagAction: cmm.ActionTagAccumulation, TagStatus: cmm.AgentThesisStatusPending.Tag, Origin: cmm.UserPrivilegeSuperUser.Tag, CreatedDate: companyNow.AddDate(0, 0, -1)},
				{ID: "6ae901f5afd9306d1f1f3b70", TagAsset: "BTC", TagAction: cmm.ActionTagBuy, TagStatus: cmm.AgentThesisStatusProcessed.Tag, Origin: cmm.UserPrivilegeAgent.Tag, CreatedDate: companyNow.AddDate(0, 0, -2)},
				{ID: "6ae901f5afd9306d1f1f3b71", TagAsset: "BTC", TagAction: cmm.ActionTagSell, TagStatus: cmm.AgentThesisStatusProcessed.Tag, Origin: cmm.UserPrivilegeAgent.Tag, CreatedDate: companyNow.AddDate(0, 0, -6)},
			},
			Runs: []models.AgentHistoryRun{{ID: idRunRejected, Reviews: []models.AgentHistoryReview{{Decision: "REJECT", Comment: comment}}}},
			Proposals: []models.AgentHistoryProposal{
				{ID: idProposalPend, TagType: cmm.AgentProposalTypeConditionRetire.Tag, IDCondition: &pendingRetire, TagStatus: cmm.AgentProposalStatusPending.Tag},
			},
		},
	}
}

func snapshotEvidence(ref string) []agents.AnalystEvidence {
	return []agents.AnalystEvidence{{Source: agents.EvidenceSourceSnapshot, Ref: ref, Fact: "Fear and Greed en 4, miedo extremo"}}
}

// validIdeas una idea valida de cada tipo
func validIdeas() []agents.AnalystIdea {
	rationale := "El miedo extremo persiste hace tres semanas con la liquidez estable"
	return []agents.AnalystIdea{
		{Kind: agents.IdeaKindThesis, Title: "BTC en miedo extremo", TagAsset: "BTC", TagAction: cmm.ActionTagAccumulation,
			Thesis: "BTC en pullback a la SMA 200 diaria con miedo extremo, horizonte de uno a dos meses", Rationale: rationale,
			Evidence: snapshotEvidence("signals:FNG-BELOW-40"), Payload: map[string]any{}, Confidence: agents.ConfidenceMedium},
		{Kind: cmm.AgentProposalTypeAsset.Tag, Title: "Cubrir Solana", Rationale: rationale,
			Evidence: snapshotEvidence("assets:BTC"), Payload: map[string]any{"tag": "SOL", "name": "Solana", "typeTag": "CRYPTO"}, Confidence: agents.ConfidenceLow},
		{Kind: cmm.AgentProposalTypeConditionAdjust.Tag, Title: "Bajar el umbral del miedo", IdCondition: idFngActive, Rationale: rationale,
			Evidence: snapshotEvidence("conditions:FNG-BELOW-40"), Payload: map[string]any{"parametersCallback": map[string]any{"threshold": 30.0}, "intervalSeconds": 3600.0}, Confidence: agents.ConfidenceMedium},
		{Kind: cmm.AgentProposalTypeConditionRetire.Tag, Title: "Retirar la codicia extrema", IdCondition: idFngInactive, Rationale: rationale,
			Evidence: snapshotEvidence("performance:BTC-RSI"), Payload: map[string]any{}, Confidence: agents.ConfidenceLow},
		{Kind: cmm.AgentProposalTypeCallback.Tag, Title: "Leer la curva 2s10s", Rationale: rationale,
			Evidence: snapshotEvidence("history.runs:" + idRunRejected), Payload: map[string]any{"provider": "FRED", "data": "T10Y2Y", "rule": "pendiente positiva"}, Confidence: agents.ConfidenceHigh},
	}
}

func requireNoProblems(t *testing.T, problems []string) {
	t.Helper()
	if len(problems) != 0 {
		t.Fatalf("problemas inesperados:\n%s", strings.Join(problems, "\n"))
	}
}

func requireProblem(t *testing.T, problems []string, want string) {
	t.Helper()
	for _, problem := range problems {
		if strings.Contains(problem, want) {
			return
		}
	}
	t.Errorf("no aparece %q en:\n%s", want, strings.Join(problems, "\n"))
}

func TestValidateAnalystOutputValid(t *testing.T) {
	t.Parallel()

	out := agents.AnalystOutput{Role: agents.RoleMacroeconomist, Summary: "Regimen de miedo con la FED en pausa", Ideas: validIdeas()}
	// El macroeconomista puede citar la web
	out.Ideas[0].Evidence = append(out.Ideas[0].Evidence, agents.AnalystEvidence{Source: agents.EvidenceSourceWeb, Ref: "https://www.federalreserve.gov/newsevents.htm", Fact: "La FED mantuvo la tasa"})

	requireNoProblems(t, agents.ValidateAnalystOutput(out, agents.RoleMacroeconomist, companySnapshot()))

	// Una idea de tipo FEATURE tambien es valida
	feature := agents.AnalystIdea{Kind: cmm.AgentProposalTypeFeature.Tag, Title: "Arreglar Google Trends", Rationale: "Las cuatro condiciones de Trends fallan siempre",
		Evidence: snapshotEvidence("signals:FNG-BELOW-40"), Payload: featurePayload(), Confidence: agents.ConfidenceHigh}
	out.Ideas = []agents.AnalystIdea{feature}
	requireNoProblems(t, agents.ValidateAnalystOutput(out, agents.RoleMacroeconomist, companySnapshot()))

	// Permitir una serie nueva cita el callback que la leeria y la API que no la acepta
	snapshot := companySnapshot()
	snapshot.Callbacks = agents.NewSnapshotCallbacks()
	snapshot.Apis = []agents.SnapshotApi{{Tag: "FRED-SERIES"}}
	out.Ideas[0].Evidence = append(snapshotEvidence("callbacks:FredSeriesSlopeAbove"), snapshotEvidence("apis:FRED-SERIES")...)
	requireNoProblems(t, agents.ValidateAnalystOutput(out, agents.RoleMacroeconomist, snapshot))
	out.Ideas[0].Evidence = snapshotEvidence("callbacks:NoExiste")
	requireProblem(t, agents.ValidateAnalystOutput(out, agents.RoleMacroeconomist, snapshot), "no existe en el snapshot")
}

// featurePayload payload minimo valido de una propuesta FEATURE
func featurePayload() map[string]any {
	return map[string]any{"description": "Revisar el CSV", "benefit": "Las condiciones de Trends vuelven a leer datos", "work": "Subir el CSV de nuevo"}
}

func TestValidateFeaturePayload(t *testing.T) {
	t.Parallel()

	newValue := func() map[string]any {
		return map[string]any{"value": "T10Y2Y", "meaning": "Tasa a 10 años menos tasa a 2 años"}
	}
	tests := []struct {
		name string
		edit func(payload map[string]any)
		want string
	}{
		{"sin valores nuevos", func(payload map[string]any) {
			delete(payload, "api")
			delete(payload, "parameter")
			delete(payload, "values")
		}, ""},
		{"con valores nuevos", func(payload map[string]any) {}, ""},
		{"sin descripcion", func(payload map[string]any) { delete(payload, "description") }, "falta payload.description"},
		{"sin beneficio", func(payload map[string]any) { payload["benefit"] = " " }, "falta payload.benefit"},
		{"sin trabajo", func(payload map[string]any) { delete(payload, "work") }, "falta payload.work"},
		{"valores sin api", func(payload map[string]any) { delete(payload, "api") }, "falta payload.api"},
		{"valores sin parametro", func(payload map[string]any) { delete(payload, "parameter") }, "falta payload.parameter"},
		{"api inexistente", func(payload map[string]any) { payload["api"] = "NO-EXISTE" }, `payload.api "NO-EXISTE" no existe`},
		{"api sin valores", func(payload map[string]any) { delete(payload, "values") }, "payload.values debe ser una lista"},
		{"valores como texto", func(payload map[string]any) { payload["values"] = "T10Y2Y" }, "payload.values debe ser una lista"},
		{"valor que no es objeto", func(payload map[string]any) { payload["values"] = []any{"T10Y2Y"} }, "values[0]: falta payload.value"},
		{"valor sin significado", func(payload map[string]any) {
			payload["values"] = []any{newValue(), map[string]any{"value": "DFII10"}}
		}, "values[1]: falta payload.meaning"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			payload := featurePayload()
			payload["api"] = "FRED-SERIES"
			payload["parameter"] = "series_id"
			payload["values"] = []any{newValue()}
			tt.edit(payload)

			snapshot := companySnapshot()
			snapshot.Apis = []agents.SnapshotApi{{Tag: "FRED-SERIES"}}
			idea := agents.AnalystIdea{Kind: cmm.AgentProposalTypeFeature.Tag, Title: "Permitir series nuevas", Rationale: "Las cuatro condiciones de Trends fallan siempre",
				Evidence: snapshotEvidence("apis:FRED-SERIES"), Payload: payload, Confidence: agents.ConfidenceHigh}
			out := agents.AnalystOutput{Role: agents.RoleMacroeconomist, Summary: "Regimen de miedo con la FED en pausa", Ideas: []agents.AnalystIdea{idea}}

			problems := agents.ValidateAnalystOutput(out, agents.RoleMacroeconomist, snapshot)
			if tt.want == "" {
				requireNoProblems(t, problems)
				return
			}
			requireProblem(t, problems, tt.want)
		})
	}
}

func TestValidateAnalystOutputProblems(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		role string
		edit func(out *agents.AnalystOutput)
		want string
	}{
		{"rol distinto", agents.RoleTrendAnalyst, func(out *agents.AnalystOutput) {}, `role: "MACROECONOMIST"`},
		{"sin resumen", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { out.Summary = " " }, "summary"},
		{"demasiadas ideas", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { out.Ideas = append(out.Ideas, out.Ideas[4]) }, "el maximo es 5"},
		{"asset inexistente", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { out.Ideas[0].TagAsset = "SOL" }, `el asset "SOL" no existe`},
		{"accion inexistente", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { out.Ideas[0].TagAction = "HOLD" }, `la accion "HOLD" no existe`},
		{"accion fuera del catalogo", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { out.Ideas[0].TagAction = cmm.ActionTagBuy }, `la accion "BUY" no existe en c-trd, clasifique la tesis en una de las existentes: ACCUMULATION, SHORT`},
		{"tesis ya en cola", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { out.Ideas[0].TagAsset = "AMZN" }, "ya hay una tesis de AMZN ACCUMULATION en la cola"},
		{"tesis corta", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { out.Ideas[0].Thesis = "BTC sube" }, "ideas[0].thesis"},
		{"tesis con payload", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { out.Ideas[0].Payload = map[string]any{"x": 1} }, "una tesis no lleva idCondition ni payload"},
		{"dos tesis iguales", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { out.Ideas[1] = out.Ideas[0] }, "otra idea ya es una tesis de BTC ACCUMULATION"},
		{"titulo corto", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { out.Ideas[1].Title = "Sol" }, "ideas[1].title"},
		{"asset ya existe", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { out.Ideas[1].Payload["tag"] = "BTC" }, "el asset BTC ya existe"},
		{"asset en minusculas", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { out.Ideas[1].Payload["tag"] = "sol" }, "payload.tag"},
		{"asset sin nombre", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { delete(out.Ideas[1].Payload, "name") }, "falta payload.name"},
		{"propuesta con accion", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { out.Ideas[1].TagAction = cmm.ActionTagBuy }, "una propuesta no lleva tagAction ni thesis"},
		{"callback con idCondition", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { out.Ideas[4].IdCondition = idFngActive }, "solo PROPOSAL-CONDITION-ADJUST y PROPOSAL-CONDITION-RETIRE llevan idCondition"},
		{"condicion inexistente", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { out.Ideas[2].IdCondition = "6ae8fcecafd9306d1f1f3b00" }, "no existe en el snapshot"},
		{"condicion rechazada", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { out.Ideas[3].IdCondition = idRejected }, "esta en STATUS-NOT-APPROVED"},
		{"retiro ya pendiente", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { out.Ideas[3].IdCondition = idPendingRetir }, "ya hay una propuesta PROPOSAL-CONDITION-RETIRE pendiente"},
		{"ajuste vacio", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { out.Ideas[2].Payload = map[string]any{} }, "parametersCallback y/o payload.intervalSeconds"},
		{"ajuste con parametro ajeno", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) {
			out.Ideas[2].Payload["parametersCallback"] = map[string]any{"window": 10.0}
		}, `no tiene el parametro "window"`},
		{"ajuste de intervalo bajo", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { out.Ideas[2].Payload["intervalSeconds"] = 60.0 }, "menor que 900"},
		{"ajuste de condicion de webhook", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { out.Ideas[2].IdCondition = idWebhookCond }, "no tiene callback"},
		{"callback sin regla", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { delete(out.Ideas[4].Payload, "rule") }, "falta payload.rule"},
		{"tipo invalido", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { out.Ideas[4].Kind = "PROPOSAL-CTO" }, `kind "PROPOSAL-CTO" invalido`},
		{"confianza invalida", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { out.Ideas[0].Confidence = "MAX" }, `confidence "MAX" invalida`},
		{"sin evidencia", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { out.Ideas[0].Evidence = nil }, "evidence debe tener entre 1 y 8"},
		{"referencia inventada", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { out.Ideas[0].Evidence[0].Ref = "signals:VIX-ABOVE-30" }, `"signals:VIX-ABOVE-30" no existe en el snapshot`},
		{"parte desconocida", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { out.Ideas[0].Evidence[0].Ref = "market:BTC" }, "<parte>:<clave>"},
		{"parte vacia", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) {
			out.Ideas[0].Evidence[0].Ref = "history.theses:6ae901f5afd9306d1f1f3b99"
		}, "no existe en el snapshot"},
		{"web en el financiero", agents.RoleFinancialAnalyst, func(out *agents.AnalystOutput) {
			out.Role = agents.RoleFinancialAnalyst
			out.Ideas[0].Evidence[0] = agents.AnalystEvidence{Source: agents.EvidenceSourceWeb, Ref: "https://example.com", Fact: "Un dato de la web"}
		}, "este rol no puede citar la web"},
		{"web sin https", agents.RoleTrendAnalyst, func(out *agents.AnalystOutput) {
			out.Role = agents.RoleTrendAnalyst
			out.Ideas[0].Evidence[0] = agents.AnalystEvidence{Source: agents.EvidenceSourceWeb, Ref: "http://example.com", Fact: "Un dato de la web"}
		}, "debe ser una URL https"},
		{"fuente invalida", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { out.Ideas[0].Evidence[0].Source = "RUMOR" }, `source "RUMOR" invalido`},
		{"dato vacio", agents.RoleMacroeconomist, func(out *agents.AnalystOutput) { out.Ideas[0].Evidence[0].Fact = "" }, "evidence[0].fact"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			out := agents.AnalystOutput{Role: agents.RoleMacroeconomist, Summary: "Regimen de miedo", Ideas: validIdeas()}
			tt.edit(&out)
			requireProblem(t, agents.ValidateAnalystOutput(out, tt.role, companySnapshot()), tt.want)
		})
	}
}

// ceoInputWithIdeas entrada del CEO con las ideas validas del macroeconomista y una del financiero
func ceoInputWithIdeas() agents.CeoInput {
	reports := map[string]agents.AnalystOutput{
		agents.RoleMacroeconomist:   {Role: agents.RoleMacroeconomist, Summary: "Miedo", Ideas: validIdeas()[:3]},
		agents.RoleFinancialAnalyst: {Role: agents.RoleFinancialAnalyst, Summary: "Muestra chica", Ideas: validIdeas()[3:4]},
	}
	return agents.NewCeoInput(reports, companySnapshot(), companyNow)
}

func validCeoOutput() agents.CeoOutput {
	rationale := "El miedo extremo persiste hace tres semanas con la liquidez estable"
	return agents.CeoOutput{
		Memo: "Semana de miedo extremo con la FED en pausa. Encolada una tesis de BTC y propuesto ajustar el umbral del miedo.",
		Theses: []agents.CeoThesis{{TagAsset: "BTC", TagAction: cmm.ActionTagAccumulation, ProposedBy: agents.RoleMacroeconomist, Rationale: rationale,
			Thesis: strings.Repeat("BTC en pullback a la SMA 200 diaria con miedo extremo. ", 5), SourceIdeas: []string{"MACROECONOMIST-1"}}},
		Proposals: []agents.CeoProposal{{TagType: cmm.AgentProposalTypeConditionAdjust.Tag, ProposedBy: agents.RoleCeo, Title: "Bajar el umbral del miedo",
			Rationale: rationale, IdCondition: idFngActive, Payload: map[string]any{"parametersCallback": map[string]any{"threshold": 30.0}},
			Evidence: []string{"signals:FNG-BELOW-40 acceptedPct 100"}, SourceIdeas: []string{"MACROECONOMIST-3", "FINANCIAL_ANALYST-1"}}},
		Discarded: []agents.CeoDiscard{{IdeaID: "MACROECONOMIST-2", Reason: "sin cupo esta semana"}},
	}
}

func TestValidateCeoOutputValid(t *testing.T) {
	t.Parallel()

	input := ceoInputWithIdeas()
	// Dos tesis del agente en la ventana del cupo (cmm.AgentThesesQuotaWindow): quedan 3
	if input.ThesesQuotaLeft != 3 {
		t.Fatalf("thesesQuotaLeft = %d, se esperaba 3", input.ThesesQuotaLeft)
	}
	requireNoProblems(t, agents.ValidateCeoOutput(validCeoOutput(), input))

	// Semana tranquila: nada encolado, todo descartado
	quiet := agents.CeoOutput{Memo: strings.Repeat("Semana tranquila. ", 4), Theses: []agents.CeoThesis{}, Proposals: []agents.CeoProposal{}}
	for _, id := range []string{"MACROECONOMIST-1", "MACROECONOMIST-2", "MACROECONOMIST-3", "FINANCIAL_ANALYST-1"} {
		quiet.Discarded = append(quiet.Discarded, agents.CeoDiscard{IdeaID: id, Reason: "muestra chica"})
	}
	requireNoProblems(t, agents.ValidateCeoOutput(quiet, input))
}

func TestValidateCeoOutputProblems(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		edit  func(out *agents.CeoOutput)
		input func(input *agents.CeoInput)
		want  string
	}{
		{"memo corto", func(out *agents.CeoOutput) { out.Memo = "Nada" }, nil, "memo"},
		{"sin cupo", func(out *agents.CeoOutput) {}, func(input *agents.CeoInput) { input.ThesesQuotaLeft = 0 }, "el cupo que queda esta semana es 0"},
		{"demasiadas propuestas", func(out *agents.CeoOutput) {}, func(input *agents.CeoInput) { input.MaxProposals = 0 }, "propuestas, el maximo es 0"},
		{"idea sin decidir", func(out *agents.CeoOutput) { out.Discarded = nil }, nil, "idea MACROECONOMIST-2: no se uso ni se descarto"},
		{"idea usada dos veces", func(out *agents.CeoOutput) {
			out.Discarded = append(out.Discarded, agents.CeoDiscard{IdeaID: "MACROECONOMIST-1", Reason: "repetida"})
		}, nil, "la idea MACROECONOMIST-1 ya esta en theses[0]"},
		{"idea inexistente", func(out *agents.CeoOutput) { out.Theses[0].SourceIdeas = []string{"CEO-1"} }, nil, `la idea "CEO-1" no existe`},
		{"tesis sin ideas", func(out *agents.CeoOutput) { out.Theses[0].SourceIdeas = nil }, nil, "theses[0]: sourceIdeas vacio"},
		{"tesis repetida", func(out *agents.CeoOutput) {
			copyThesis := out.Theses[0]
			copyThesis.SourceIdeas = []string{"MACROECONOMIST-2"}
			out.Theses = append(out.Theses, copyThesis)
			out.Discarded = nil
		}, nil, "ya hay otra tesis de BTC ACCUMULATION"},
		{"tesis de asset nuevo", func(out *agents.CeoOutput) { out.Theses[0].TagAsset = "SOL" }, nil, `el asset "SOL" no existe`},
		{"accion fuera del catalogo", func(out *agents.CeoOutput) { out.Theses[0].TagAction = cmm.ActionTagBuy }, nil, `theses[0]: la accion "BUY" no existe en c-trd`},
		{"proposedBy CTO", func(out *agents.CeoOutput) { out.Theses[0].ProposedBy = "CTO" }, nil, `proposedBy "CTO" invalido`},
		{"tipo de propuesta invalido", func(out *agents.CeoOutput) { out.Proposals[0].TagType = agents.IdeaKindThesis }, nil, `tagType "THESIS" no es un tipo de propuesta`},
		{"propuesta sin evidencia", func(out *agents.CeoOutput) { out.Proposals[0].Evidence = nil }, nil, "evidence debe tener entre 1 y 20"},
		{"propuesta sin titulo", func(out *agents.CeoOutput) { out.Proposals[0].Title = "" }, nil, "proposals[0].title"},
		{"propuesta de condicion rechazada", func(out *agents.CeoOutput) { out.Proposals[0].IdCondition = idRejected }, nil, "esta en STATUS-NOT-APPROVED"},
		{"descarte sin razon", func(out *agents.CeoOutput) { out.Discarded[0].Reason = "" }, nil, "discarded[0].reason"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			input := ceoInputWithIdeas()
			if tt.input != nil {
				tt.input(&input)
			}
			out := validCeoOutput()
			tt.edit(&out)
			requireProblem(t, agents.ValidateCeoOutput(out, input), tt.want)
		})
	}
}

func TestNewCeoInput(t *testing.T) {
	t.Parallel()

	reports := map[string]agents.AnalystOutput{
		agents.RoleFinancialAnalyst: {Role: agents.RoleFinancialAnalyst, Summary: "F", Ideas: validIdeas()[:1]},
		agents.RoleMacroeconomist:   {Role: agents.RoleMacroeconomist, Summary: "M", Ideas: validIdeas()[:2]},
	}
	input := agents.NewCeoInput(reports, companySnapshot(), companyNow)

	// En el orden de AnalystRoles, sin el analista que no respondio
	if len(input.Analysts) != 2 || input.Analysts[0].Role != agents.RoleMacroeconomist || input.Analysts[1].Role != agents.RoleFinancialAnalyst {
		t.Fatalf("analistas = %+v", input.Analysts)
	}
	ids := []string{input.Analysts[0].Ideas[0].ID, input.Analysts[0].Ideas[1].ID, input.Analysts[1].Ideas[0].ID}
	if !slices.Equal(ids, []string{"MACROECONOMIST-1", "MACROECONOMIST-2", "FINANCIAL_ANALYST-1"}) {
		t.Errorf("ids = %v", ids)
	}
	if input.Today != "2026-12-17" || input.MaxProposals != agents.MaxProposalsPerRun || input.ThesesQuotaLeft != 3 {
		t.Errorf("today = %s maxProposals = %d quota = %d", input.Today, input.MaxProposals, input.ThesesQuotaLeft)
	}

	// La idea va plana en el JSON junto a su id
	encoded, _ := json.Marshal(input.Analysts[0].Ideas[0])
	if !strings.Contains(string(encoded), `"id":"MACROECONOMIST-1","kind":"THESIS"`) {
		t.Errorf("idea del CEO = %s", encoded)
	}
}

func TestNewAnalystInput(t *testing.T) {
	t.Parallel()

	for role, wantWeb := range map[string]bool{agents.RoleMacroeconomist: true, agents.RoleTrendAnalyst: true, agents.RoleFinancialAnalyst: false} {
		input := agents.NewAnalystInput(role, companySnapshot(), companyNow)
		if input.Role != role || input.WebSearch != wantWeb || input.MaxIdeas != agents.MaxIdeasPerAnalyst || input.ThesesQuotaLeft != 3 {
			t.Errorf("%s: %+v", role, input)
		}
	}
}

func TestThesesQuotaLeft(t *testing.T) {
	t.Parallel()

	agentThesis := func(created time.Time) models.AgentHistoryThesis {
		return models.AgentHistoryThesis{Origin: cmm.UserPrivilegeAgent.Tag, CreatedDate: created}
	}
	window := companyNow.Add(-cmm.AgentThesesQuotaWindow)

	tests := []struct {
		name   string
		theses []models.AgentHistoryThesis
		want   int
	}{
		{"sin tesis", nil, cmm.AgentThesesPerWeekByAgent},
		{"las del super usuario no cuentan", []models.AgentHistoryThesis{{Origin: cmm.UserPrivilegeSuperUser.Tag, CreatedDate: companyNow}}, cmm.AgentThesesPerWeekByAgent},
		{"justo en el borde de la ventana cuenta", []models.AgentHistoryThesis{agentThesis(window)}, cmm.AgentThesesPerWeekByAgent - 1},
		{"antes de la ventana no cuenta", []models.AgentHistoryThesis{agentThesis(window.Add(-time.Second))}, cmm.AgentThesesPerWeekByAgent},
		{"las del jueves anterior no ocupan el cupo de este", []models.AgentHistoryThesis{agentThesis(companyNow.AddDate(0, 0, -7).Add(time.Hour))}, cmm.AgentThesesPerWeekByAgent},
		{"nunca negativo", slices.Repeat([]models.AgentHistoryThesis{agentThesis(companyNow)}, 7), 0},
	}
	for _, tt := range tests {
		if got := agents.ThesesQuotaLeft(models.AgentHistory{Theses: tt.theses}, companyNow); got != tt.want {
			t.Errorf("%s: %d, se esperaba %d", tt.name, got, tt.want)
		}
	}
}

func TestClaudeCLIArgs(t *testing.T) {
	t.Parallel()

	argValue := func(args []string, flag string) (string, bool) {
		index := slices.Index(args, flag)
		if index < 0 || index+1 >= len(args) {
			return "", false
		}
		return args[index+1], true
	}

	// Sin herramientas: todo bloqueado, 3 turnos y sin --allowedTools
	args, err := agents.ClaudeCLI{}.Args("prompt")
	testutil.RequireEmptyError(t, err)
	blocked, _ := argValue(args, "--disallowedTools")
	for _, tool := range []string{"Bash", "WebSearch", "WebFetch", "Read", "Write"} {
		if !slices.Contains(strings.Split(blocked, ","), tool) {
			t.Errorf("sin herramientas: %s no esta bloqueada (%s)", tool, blocked)
		}
	}
	if turns, _ := argValue(args, "--max-turns"); turns != "3" {
		t.Errorf("max-turns = %s, se esperaba 3", turns)
	}
	if slices.Contains(args, "--allowedTools") || slices.Contains(args, "--model") {
		t.Errorf("args = %v", args)
	}

	// WebSearch: se quita de las bloqueadas y se permite; el resto sigue bloqueado (tambien WebFetch)
	args, err = agents.ClaudeCLI{AllowedTools: []string{"WebSearch"}, MaxTurns: agents.WebSearchMaxTurns, Model: "opus"}.Args("prompt")
	testutil.RequireEmptyError(t, err)
	blocked, _ = argValue(args, "--disallowedTools")
	if slices.Contains(strings.Split(blocked, ","), "WebSearch") || !slices.Contains(strings.Split(blocked, ","), "WebFetch") || !slices.Contains(strings.Split(blocked, ","), "Bash") {
		t.Errorf("con WebSearch: bloqueadas = %s", blocked)
	}
	if allowed, _ := argValue(args, "--allowedTools"); allowed != "WebSearch" {
		t.Errorf("allowedTools = %q", allowed)
	}
	if turns, _ := argValue(args, "--max-turns"); turns != "12" {
		t.Errorf("max-turns = %s, se esperaba 12", turns)
	}
	if model, _ := argValue(args, "--model"); model != "opus" {
		t.Errorf("model = %q", model)
	}

	// Nunca se habilita una herramienta que ejecuta o lee archivos
	for _, tool := range []string{"Bash", "WebFetch", "Read", "Write"} {
		_, err = agents.ClaudeCLI{AllowedTools: []string{"WebSearch", tool}}.Args("prompt")
		testutil.RequireTrackingCode(t, err, "AGCLAE005")
	}
}

func TestLoadCompanyPrompts(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		agents.PromptMacroeconomist:   "05_analyst",
		agents.PromptTrendAnalyst:     "05_analyst",
		agents.PromptFinancialAnalyst: "05_analyst",
		agents.PromptCeo:              "08_ceo",
	}
	for name, schema := range tests {
		prompt, err := agents.LoadCompanyPrompt(name)
		testutil.RequireEmptyError(t, err)
		if !strings.HasPrefix(prompt, "# c-trd agents company — shared context") {
			t.Errorf("%s: no empieza con la guia comun", name)
		}
		if !strings.Contains(prompt, "## Security (read carefully)") || !strings.Contains(prompt, "(schemas/"+schema+".schema.json)\n\n```json") {
			t.Errorf("%s: sin la seccion de seguridad o sin su schema %s", name, schema)
		}
	}
	if role := agents.AnalystPrompts[agents.RoleTrendAnalyst]; role != agents.PromptTrendAnalyst {
		t.Errorf("prompt del analista de tendencias = %s", role)
	}

	_, err := agents.LoadCompanyPrompt("99_no_existe")
	testutil.RequireTrackingCode(t, err, "AGOUTE001")
}

// schemaRequired propiedades obligatorias de un objeto del schema, siguiendo path (propiedad -> items)
func schemaRequired(t *testing.T, file string, path ...string) []string {
	t.Helper()
	raw, err := os.ReadFile("../../agents/schemas/" + file)
	if err != nil {
		t.Fatalf("leer %s: %v", file, err)
	}
	var node map[string]any
	if err := json.Unmarshal(raw, &node); err != nil {
		t.Fatalf("%s no es JSON: %v", file, err)
	}
	for _, property := range path {
		node = node["properties"].(map[string]any)[property].(map[string]any)["items"].(map[string]any)
	}
	required := []string{}
	for _, name := range node["required"].([]any) {
		required = append(required, name.(string))
	}
	slices.Sort(required)
	return required
}

// jsonFields nombres JSON de los campos de un struct (los embebidos se aplanan)
func jsonFields(value any) []string {
	fields := []string{}
	var walk func(typ reflect.Type)
	walk = func(typ reflect.Type) {
		for i := range typ.NumField() {
			field := typ.Field(i)
			if field.Anonymous {
				walk(field.Type)
				continue
			}
			fields = append(fields, strings.Split(field.Tag.Get("json"), ",")[0])
		}
	}
	walk(reflect.TypeOf(value))
	slices.Sort(fields)
	return fields
}

// TestCompanySchemasMatchTypes los schemas y los tipos de Go deben tener los mismos campos: DecodeAgentOutput
// rechaza campos desconocidos y el schema es lo que lee el agente
func TestCompanySchemasMatchTypes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		got   []string
		value any
	}{
		{"analista", schemaRequired(t, "05_analyst.schema.json"), agents.AnalystOutput{}},
		{"idea", schemaRequired(t, "05_analyst.schema.json", "ideas"), agents.AnalystIdea{}},
		{"evidencia", schemaRequired(t, "05_analyst.schema.json", "ideas", "evidence"), agents.AnalystEvidence{}},
		{"CEO", schemaRequired(t, "08_ceo.schema.json"), agents.CeoOutput{}},
		{"tesis del CEO", schemaRequired(t, "08_ceo.schema.json", "theses"), agents.CeoThesis{}},
		{"propuesta del CEO", schemaRequired(t, "08_ceo.schema.json", "proposals"), agents.CeoProposal{}},
		{"descarte del CEO", schemaRequired(t, "08_ceo.schema.json", "discarded"), agents.CeoDiscard{}},
	}
	for _, tt := range tests {
		if want := jsonFields(tt.value); !slices.Equal(tt.got, want) {
			t.Errorf("%s: schema %v, Go %v", tt.name, tt.got, want)
		}
	}
}

func TestDecodeCompanyOutputs(t *testing.T) {
	t.Parallel()

	analyst := "Aqui va:\n```json\n" + `{"role":"TREND_ANALYST","summary":"Rotacion a altcoins","ideas":[{"kind":"PROPOSAL-ASSET","title":"Cubrir Solana",
"tagAsset":"","tagAction":"","idCondition":"","thesis":"","rationale":"Lidera la rotacion a altcoins hace un mes",
"evidence":[{"source":"SNAPSHOT","ref":"signals:FNG-BELOW-40","fact":"miedo extremo"}],"payload":{"tag":"SOL","name":"Solana","typeTag":"CRYPTO"},"confidence":"LOW"}]}` + "\n```"
	out, _, err := agents.DecodeAgentOutput[agents.AnalystOutput](analyst)
	testutil.RequireEmptyError(t, err)
	if len(out.Ideas) != 1 || out.Ideas[0].Payload["tag"] != "SOL" {
		t.Fatalf("analista = %+v", out)
	}
	requireNoProblems(t, agents.ValidateAnalystOutput(out, agents.RoleTrendAnalyst, companySnapshot()))

	// Un campo que no esta en el schema se rechaza
	_, _, err = agents.DecodeAgentOutput[agents.CeoOutput](`{"memo":"m","theses":[],"proposals":[],"discarded":[],"priority":1}`)
	testutil.RequireTrackingCode(t, err, "AGOUTE005")
}
