package agents

import (
	"fmt"
	"time"

	cmm "c_trd/common"
	"c_trd/models"
)

// Empresa de agentes (fase 0 del agent_runner): tres analistas leen el snapshot y proponen ideas; el CEO las deduplica,
// prioriza y decide que tesis van a la cola (agent_theses) y que propuestas a agent_proposals. Todo queda pendiente de
// revision del super usuario. Este archivo tiene los tipos (1:1 con schemas/05_analyst y schemas/08_ceo), las entradas
// y el cupo; las validaciones estan en company_gates.go y la ejecucion en company_runner.go

// Roles de la empresa: son los proposedBy que aceptan las rutas de tesis y de propuestas
const (
	RoleMacroeconomist   = "MACROECONOMIST"
	RoleTrendAnalyst     = "TREND_ANALYST"
	RoleFinancialAnalyst = "FINANCIAL_ANALYST"
	RoleCeo              = "CEO"
)

// AnalystRoles analistas en el orden en que corren y en el que el CEO recibe sus ideas
var AnalystRoles = []string{RoleMacroeconomist, RoleTrendAnalyst, RoleFinancialAnalyst}

// AnalystPrompts prompt de cada analista
var AnalystPrompts = map[string]string{
	RoleMacroeconomist:   PromptMacroeconomist,
	RoleTrendAnalyst:     PromptTrendAnalyst,
	RoleFinancialAnalyst: PromptFinancialAnalyst,
}

// WebSearchRoles analistas que pueden buscar en la web (decision del super usuario). El financiero y el CEO trabajan
// solo con el snapshot
var WebSearchRoles = map[string]bool{RoleMacroeconomist: true, RoleTrendAnalyst: true}

// IdeaKindThesis idea que va a la cola de tesis. El resto de los tipos son los de AGENT_PROPOSAL_TYPE
const IdeaKindThesis = "THESIS"

// Fuentes de la evidencia de una idea
const (
	EvidenceSourceSnapshot = "SNAPSHOT"
	EvidenceSourceWeb      = "WEB"
)

// Confianza del analista en una idea
const (
	ConfidenceLow    = "LOW"
	ConfidenceMedium = "MEDIUM"
	ConfidenceHigh   = "HIGH"
)

// Limites de la empresa (mas estrictos que los de las rutas)
const (
	MaxIdeasPerAnalyst  = 5
	MaxProposalsPerRun  = 5
	MaxEvidencePerIdea  = 8
	MaxCeoEvidence      = 20
	MaxAnalystSummary   = 1500
	MinCeoMemo          = 50
	MaxCeoMemo          = 3500 // Telegram corta los mensajes en 4096
	MaxEvidenceRefChars = 300
	MinEvidenceFact     = 5
	MaxEvidenceFact     = 500
	MaxCeoEvidenceChars = 1000
	MinTitleChars       = 5
	MaxTitleChars       = 200
	MinThesisChars      = 20
	MaxThesisChars      = 2000
	MinRationaleChars   = 20
	MaxRationaleChars   = 4000
	MinReasonChars      = 5
	MaxReasonChars      = 500
	// Maximo de turnos de claude -p para un analista con WebSearch (cada busqueda usa un turno)
	WebSearchMaxTurns = 12
)

// ---------- Analistas ----------

// AnalystEvidence dato que respalda una idea: una referencia al snapshot (<parte>:<clave>) o una URL de la web
type AnalystEvidence struct {
	Source string `json:"source"`
	Ref    string `json:"ref"`
	Fact   string `json:"fact"`
}

// AnalystIdea idea candidata de un analista. Segun kind usa tagAsset/tagAction/thesis (THESIS), idCondition
// (PROPOSAL-CONDITION-ADJUST y RETIRE) y payload (todas las propuestas)
type AnalystIdea struct {
	Kind        string            `json:"kind"`
	Title       string            `json:"title"`
	TagAsset    string            `json:"tagAsset"`
	TagAction   string            `json:"tagAction"`
	IdCondition string            `json:"idCondition"`
	Thesis      string            `json:"thesis"`
	Rationale   string            `json:"rationale"`
	Evidence    []AnalystEvidence `json:"evidence"`
	Payload     map[string]any    `json:"payload"`
	Confidence  string            `json:"confidence"`
}

// AnalystOutput salida de un analista (schemas/05_analyst.schema.json)
type AnalystOutput struct {
	Role    string        `json:"role"`
	Summary string        `json:"summary"`
	Ideas   []AnalystIdea `json:"ideas"`
}

// AnalystInput entrada de un analista
type AnalystInput struct {
	Role            string   `json:"role"`
	Today           string   `json:"today"`
	WebSearch       bool     `json:"webSearch"`
	MaxIdeas        int      `json:"maxIdeas"`
	ThesesQuotaLeft int      `json:"thesesQuotaLeft"`
	Snapshot        Snapshot `json:"snapshot"`
	// Solo en los reintentos: la salida anterior y sus problemas
	PreviousAttempt *previousAttempt `json:"previousAttempt,omitempty"`
}

// NewAnalystInput entrada de un analista: el snapshot completo, el cupo de tesis que queda y si puede buscar en la web
func NewAnalystInput(role string, snapshot Snapshot, now time.Time) AnalystInput {
	return AnalystInput{
		Role:            role,
		Today:           now.UTC().Format(time.DateOnly),
		WebSearch:       WebSearchRoles[role],
		MaxIdeas:        MaxIdeasPerAnalyst,
		ThesesQuotaLeft: ThesesQuotaLeft(snapshot.History, now),
		Snapshot:        snapshot,
	}
}

// ---------- CEO ----------

// CeoIdea idea de un analista con el id con el que la referencia el CEO (<ROL>-<n>, desde 1)
type CeoIdea struct {
	ID string `json:"id"`
	AnalystIdea
}

// CeoAnalystReport salida de un analista tal como la recibe el CEO
type CeoAnalystReport struct {
	Role    string    `json:"role"`
	Summary string    `json:"summary"`
	Ideas   []CeoIdea `json:"ideas"`
}

// CeoInput entrada del CEO
type CeoInput struct {
	Today           string             `json:"today"`
	ThesesQuotaLeft int                `json:"thesesQuotaLeft"`
	MaxProposals    int                `json:"maxProposals"`
	Analysts        []CeoAnalystReport `json:"analysts"`
	Snapshot        Snapshot           `json:"snapshot"`
	// Solo en los reintentos: la salida anterior y sus problemas
	PreviousAttempt *previousAttempt `json:"previousAttempt,omitempty"`
}

// CeoThesis tesis que el CEO pone en la cola. tagAsset y tagAction se convierten en idAsset e idAction al enviarla a
// POST /operation/create/agent_thesis
type CeoThesis struct {
	TagAsset    string   `json:"tagAsset"`
	TagAction   string   `json:"tagAction"`
	Thesis      string   `json:"thesis"`
	Rationale   string   `json:"rationale"`
	ProposedBy  string   `json:"proposedBy"`
	SourceIdeas []string `json:"sourceIdeas"`
}

// CeoProposal propuesta que no es una tesis: body de POST /operation/create/agent_proposal mas sourceIdeas
type CeoProposal struct {
	TagType     string         `json:"tagType"`
	ProposedBy  string         `json:"proposedBy"`
	Title       string         `json:"title"`
	Rationale   string         `json:"rationale"`
	Payload     map[string]any `json:"payload"`
	Evidence    []string       `json:"evidence"`
	IdCondition string         `json:"idCondition"`
	SourceIdeas []string       `json:"sourceIdeas"`
}

// CeoDiscard idea descartada y por que
type CeoDiscard struct {
	IdeaID string `json:"ideaId"`
	Reason string `json:"reason"`
}

// CeoOutput salida del CEO (schemas/08_ceo.schema.json)
type CeoOutput struct {
	Memo      string        `json:"memo"`
	Theses    []CeoThesis   `json:"theses"`
	Proposals []CeoProposal `json:"proposals"`
	Discarded []CeoDiscard  `json:"discarded"`
}

// CeoIdeaID id de la idea n (desde 0) de un analista para el CEO
func CeoIdeaID(role string, index int) string {
	return fmt.Sprintf("%s-%d", role, index+1)
}

// NewCeoInput entrada del CEO: las salidas de los analistas (en el orden de AnalystRoles, saltando los que no
// respondieron) con un id por idea, el snapshot y los cupos
func NewCeoInput(reports map[string]AnalystOutput, snapshot Snapshot, now time.Time) CeoInput {
	input := CeoInput{
		Today:           now.UTC().Format(time.DateOnly),
		ThesesQuotaLeft: ThesesQuotaLeft(snapshot.History, now),
		MaxProposals:    MaxProposalsPerRun,
		Analysts:        []CeoAnalystReport{},
		Snapshot:        snapshot,
	}
	for _, role := range AnalystRoles {
		report, ok := reports[role]
		if !ok {
			continue
		}
		ideas := make([]CeoIdea, 0, len(report.Ideas))
		for i, idea := range report.Ideas {
			ideas = append(ideas, CeoIdea{ID: CeoIdeaID(role, i), AnalystIdea: idea})
		}
		input.Analysts = append(input.Analysts, CeoAnalystReport{Role: role, Summary: report.Summary, Ideas: ideas})
	}
	return input
}

// ThesesQuotaLeft tesis que la empresa aun puede crear: cmm.AgentThesesPerWeekByAgent menos las del usuario agente
// creadas en la ventana del cupo (cmm.AgentThesesQuotaWindow), igual que CreateAgentThesisDataValidate
func ThesesQuotaLeft(history models.AgentHistory, now time.Time) int {
	since := now.Add(-cmm.AgentThesesQuotaWindow)
	created := 0
	for _, thesis := range history.Theses {
		if thesis.Origin == cmm.UserPrivilegeAgent.Tag && !thesis.CreatedDate.Before(since) {
			created++
		}
	}
	return max(cmm.AgentThesesPerWeekByAgent-created, 0)
}
