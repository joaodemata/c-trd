package agents

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	cmm "c_trd/common"
	"c_trd/models"
)

// CompanyTimeout limite de la empresa dentro del total de la corrida, para que no le quite todo el tiempo a las tesis
const CompanyTimeout = 90 * time.Minute

// Largo maximo de los textos que se guardan en la corrida (la ruta acepta 4000) y problemas por intento
const (
	companyTextMax     = 3900
	companyMaxProblems = 100
)

// Company ejecuta la empresa de agentes: snapshot, analistas, CEO y creacion de sus tesis y propuestas
type Company struct {
	Client      *CtrdClient
	LLM         LLM // sin herramientas: analista financiero y CEO
	WebLLM      LLM // con WebSearch: los roles de WebSearchRoles
	MaxAttempts int // intentos por agente
	DryRun      bool
}

// CompanyResult resultado de la empresa: lo que se registra en c-trd y la salida completa del CEO
type CompanyResult struct {
	Run CompanyRunRequest `json:"run"`
	Ceo CeoOutput         `json:"ceo"`
}

// RunCompany arma el snapshot, consulta a los analistas y al CEO, crea sus tesis y propuestas y registra la corrida. Un
// analista que falla (salida invalida tras los reintentos o Claude no respondio) queda fuera de la entrada del CEO y no
// detiene al resto. Con DryRun no crea ni registra nada. El error es solo de c-trd (snapshot o registro); si fallan los
// agentes, el resultado queda en RUN-FAILED
func (c *Company) RunCompany(ctx context.Context) (CompanyResult, *cmm.ErrorHandler) {
	now := time.Now().UTC()
	result := CompanyResult{
		Run: CompanyRunRequest{
			TagStatus: cmm.AgentRunStatusFailed.Tag, StartedAt: now, Ideas: []CompanyRunIdea{}, Discarded: []CeoDiscard{},
			Theses: []string{}, Proposals: []string{}, Errors: []string{}, Steps: []RunStep{}, Instructions: []string{},
		},
		Ceo: CeoOutput{Theses: []CeoThesis{}, Proposals: []CeoProposal{}, Discarded: []CeoDiscard{}},
	}

	// Solo los agentes tienen el limite de la empresa; crear y registrar usan el de toda la corrida
	agentsCtx, cancel := context.WithTimeout(ctx, CompanyTimeout)
	defer cancel()

	snapshot, err := BuildSnapshot(agentsCtx, c.Client, now)
	if !err.IsEmtpy() {
		return result, err
	}
	// Instrucciones del super usuario que leen los agentes: c-trd las marca como leidas si la corrida termina bien
	for _, instruction := range snapshot.History.Instructions {
		result.Run.Instructions = append(result.Run.Instructions, instruction.ID)
	}

	reports := map[string]AnalystOutput{}
	for _, role := range AnalystRoles {
		log.Printf("[AGENTS] Empresa: %s", role)
		report, ok := c.runAnalyst(agentsCtx, role, snapshot, now, &result.Run)
		if ok {
			reports[role] = report
		}
	}

	if len(reports) == 0 {
		result.Run.addError("Ningun analista dio una salida valida, no se consulto al CEO")
		return result, c.record(ctx, result.Run)
	}

	input := NewCeoInput(reports, snapshot, now)
	result.Run.Ideas = companyRunIdeas(input)

	log.Printf("[AGENTS] Empresa: %s", RoleCeo)
	ceo, ok := c.runCeo(agentsCtx, input, &result.Run)
	if !ok {
		return result, c.record(ctx, result.Run)
	}
	result.Ceo = ceo
	result.Run.TagStatus = cmm.AgentRunStatusSuccess.Tag
	// Las validaciones miden los textos sin espacios al inicio ni al final; la ruta los mide completos
	result.Run.Memo = strings.TrimSpace(ceo.Memo)
	for _, discard := range ceo.Discarded {
		result.Run.Discarded = append(result.Run.Discarded, CeoDiscard{IdeaID: discard.IdeaID, Reason: strings.TrimSpace(discard.Reason)})
	}

	if c.DryRun {
		return result, cmm.NewEmptyErrorHandler()
	}
	c.createTheses(ctx, ceo.Theses, &result.Run)
	c.createProposals(ctx, ceo.Proposals, &result.Run)
	return result, c.record(ctx, result.Run)
}

// record registra la corrida aunque el limite total ya haya vencido. En un dry run no hace nada
func (c *Company) record(ctx context.Context, run CompanyRunRequest) *cmm.ErrorHandler {
	if c.DryRun {
		return cmm.NewEmptyErrorHandler()
	}
	recordCtx, cancel := finishContext(ctx)
	defer cancel()

	idCompanyRun, err := c.Client.CreateCompanyRun(recordCtx, run)
	if !err.IsEmtpy() {
		// El memo queda al menos en el log
		log.Printf("[AGENTS] Empresa: no se registro la corrida. Memo: %s", run.Memo)
		return err
	}
	log.Printf("[AGENTS] Empresa: corrida %s %s, %d tesis, %d propuestas, %d errores", idCompanyRun, run.TagStatus, len(run.Theses), len(run.Proposals), len(run.Errors))
	return cmm.NewEmptyErrorHandler()
}

func (c *Company) maxAttempts() int {
	if c.MaxAttempts <= 0 {
		return 3
	}
	return c.MaxAttempts
}

// runAnalyst consulta a un analista con sus reintentos. false si no dio una salida valida
func (c *Company) runAnalyst(ctx context.Context, role string, snapshot Snapshot, now time.Time, run *CompanyRunRequest) (AnalystOutput, bool) {
	llm := c.LLM
	if WebSearchRoles[role] {
		llm = c.WebLLM
	}
	input := NewAnalystInput(role, snapshot, now)

	return runCompanyAgent(ctx, c.maxAttempts(), llm, role, AnalystPrompts[role], run,
		func(previous *previousAttempt) any {
			input.PreviousAttempt = previous
			return input
		},
		func(out AnalystOutput) []string { return ValidateAnalystOutput(out, role, snapshot) },
	)
}

// runCeo consulta al CEO con sus reintentos. false si no dio una salida valida
func (c *Company) runCeo(ctx context.Context, input CeoInput, run *CompanyRunRequest) (CeoOutput, bool) {
	return runCompanyAgent(ctx, c.maxAttempts(), c.LLM, RoleCeo, PromptCeo, run,
		func(previous *previousAttempt) any {
			input.PreviousAttempt = previous
			return input
		},
		func(out CeoOutput) []string { return ValidateCeoOutput(out, input) },
	)
}

// runCompanyAgent llama al agente hasta que su salida pase las validaciones, reenviandole los problemas. Cada intento
// queda en los pasos de la corrida. Si Claude no responde no se reintenta: suele ser el uso del plan o el limite de tiempo
func runCompanyAgent[T any](ctx context.Context, maxAttempts int, llm LLM, role string, prompt string, run *CompanyRunRequest, newInput func(*previousAttempt) any, validate func(T) []string) (T, bool) {
	var empty T
	system, err := LoadCompanyPrompt(prompt)
	if !err.IsEmtpy() {
		run.addError(fmt.Sprintf("%s: %s", role, err.Message))
		return empty, false
	}

	var previous *previousAttempt
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		out, raw, problems, fatal := completeAgent[T](ctx, llm, system, newInput(previous))
		if !fatal.IsEmtpy() {
			run.addStep(role, attempt, raw, []string{fatal.Message})
			run.addError(fmt.Sprintf("%s: Claude no respondio: %s", role, fatal.Message))
			return empty, false
		}
		if len(problems) == 0 {
			problems = validate(out)
		}
		run.addStep(role, attempt, raw, problems)
		if len(problems) == 0 {
			return out, true
		}
		log.Printf("[AGENTS] Empresa: %s intento %d con %d problemas", role, attempt, len(problems))
		previous = &previousAttempt{Output: raw, Problems: problems}
	}
	run.addError(fmt.Sprintf("%s sin salida valida tras %d intentos", role, maxAttempts))
	return empty, false
}

// createTheses pone las tesis del CEO en la cola. Una que c-trd rechaza queda en los errores y no detiene al resto
func (c *Company) createTheses(ctx context.Context, theses []CeoThesis, run *CompanyRunRequest) {
	if len(theses) == 0 {
		return
	}

	assets, err := c.Client.ListAssets(ctx)
	if !err.IsEmtpy() {
		run.addError("No se crearon las tesis, fallo el listado de assets: " + err.Message)
		return
	}
	actions, err := c.Client.ListCatalogs(ctx, cmm.CatalogTypeAction)
	if !err.IsEmtpy() {
		run.addError("No se crearon las tesis, fallo el listado de acciones: " + err.Message)
		return
	}

	idAssets := map[string]string{}
	for _, asset := range assets {
		idAssets[asset.Tag] = asset.ID.Hex()
	}
	idActions := map[string]string{}
	for _, action := range actions {
		idActions[action.Tag] = action.ID.Hex()
	}

	for _, thesis := range theses {
		// Las validaciones ya la revisaron contra el snapshot: solo falta si se borro del catalogo durante la corrida
		if idActions[thesis.TagAction] == "" {
			run.addError(fmt.Sprintf("Tesis %s %s no creada: la accion ya no existe en el catalogo", thesis.TagAction, thesis.TagAsset))
			continue
		}
		idThesis, err := c.Client.CreateThesis(ctx, CreateThesisRequest{
			IdAsset: idAssets[thesis.TagAsset], IdAction: idActions[thesis.TagAction],
			Thesis: strings.TrimSpace(thesis.Thesis), Rationale: strings.TrimSpace(thesis.Rationale), ProposedBy: thesis.ProposedBy,
		})
		if !err.IsEmtpy() {
			run.addError(fmt.Sprintf("Tesis %s %s no creada: %s", thesis.TagAction, thesis.TagAsset, err.Message))
			continue
		}
		run.Theses = append(run.Theses, idThesis)
	}
}

// createProposals registra las propuestas del CEO. Una que c-trd rechaza queda en los errores y no detiene al resto
func (c *Company) createProposals(ctx context.Context, proposals []CeoProposal, run *CompanyRunRequest) {
	for _, proposal := range proposals {
		idProposal, err := c.Client.CreateProposal(ctx, CreateProposalRequest{
			TagType: proposal.TagType, ProposedBy: proposal.ProposedBy,
			Title: strings.TrimSpace(proposal.Title), Rationale: strings.TrimSpace(proposal.Rationale),
			Payload: proposal.Payload, Evidence: proposal.Evidence, IdCondition: proposal.IdCondition,
		})
		if !err.IsEmtpy() {
			run.addError(fmt.Sprintf("Propuesta %q no creada: %s", proposal.Title, err.Message))
			continue
		}
		run.Proposals = append(run.Proposals, idProposal)
	}
}

// companyRunIdeas resumen de las ideas que recibio el CEO
func companyRunIdeas(input CeoInput) []CompanyRunIdea {
	ideas := []CompanyRunIdea{}
	for _, report := range input.Analysts {
		for _, idea := range report.Ideas {
			ideas = append(ideas, CompanyRunIdea{
				IdeaID: idea.ID, Role: report.Role, Kind: idea.Kind, Confidence: idea.Confidence,
				Title: strings.TrimSpace(idea.Title), Rationale: strings.TrimSpace(idea.Rationale),
			})
		}
	}
	return ideas
}

// ---------- Registro de la corrida en c-trd ----------

// CompanyRunIdea resumen de una idea (mismo formato que fv.AgentCompanyIdeaFormat)
type CompanyRunIdea = models.AgentCompanyIdea

// CompanyRunRequest body de POST /operation/create/agent_company_run (fv.CreateAgentCompanyRunFormat)
type CompanyRunRequest struct {
	TagStatus string           `json:"tagStatus"`
	StartedAt time.Time        `json:"startedAt"`
	Memo      string           `json:"memo"`
	Ideas     []CompanyRunIdea `json:"ideas"`
	Discarded []CeoDiscard     `json:"discarded"`
	Theses    []string         `json:"theses"`
	Proposals []string         `json:"proposals"`
	Errors    []string         `json:"errors"`
	Steps     []RunStep        `json:"steps"`
	// Instrucciones pendientes del super usuario que venian en el snapshot
	Instructions []string `json:"instructions"`
}

func (r *CompanyRunRequest) addError(message string) {
	log.Printf("[AGENTS] Empresa: %s", message)
	r.Errors = append(r.Errors, truncateRunes(message, companyTextMax))
}

func (r *CompanyRunRequest) addStep(role string, attempt int, output map[string]any, problems []string) {
	limited := make([]string, 0, min(len(problems), companyMaxProblems))
	for _, problem := range problems[:min(len(problems), companyMaxProblems)] {
		limited = append(limited, truncateRunes(problem, companyTextMax))
	}
	r.Steps = append(r.Steps, RunStep{Agent: role, Attempt: attempt, Output: output, Problems: limited})
}
