package agents

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	cmm "c_trd/common"
	"c_trd/providers"
)

// ---------- Validaciones deterministas de la empresa de agentes (analistas y CEO) ----------
// Devuelven la lista de problemas; vacia = valida. Se reenvian al agente para que corrija. Revisan contra el snapshot
// que cada referencia exista (evita datos inventados), que solo los roles con WebSearch citen la web y las mismas
// reglas que las rutas de tesis y propuestas, para que lo que salga del CEO se pueda crear sin errores

// Partes del snapshot que puede citar la evidencia: <parte>:<clave>
const (
	evidencePartAssets           = "assets"
	evidencePartConditions       = "conditions"
	evidencePartTriggers         = "triggers"
	evidencePartCallbacks        = "callbacks"
	evidencePartApis             = "apis"
	evidencePartSignals          = "signals"
	evidencePartPerformance      = "performance"
	evidencePartHistoryTheses    = "history.theses"
	evidencePartHistoryRuns      = "history.runs"
	evidencePartHistoryProposals = "history.proposals"
)

// assetTagPattern tag de un asset nuevo (PROPOSAL-ASSET), como los existentes: BTC, XAU, BRK.B
var assetTagPattern = regexp.MustCompile(`^[A-Z0-9][A-Z0-9.-]{0,19}$`)

// memoLinkPattern enlaces en el memo: con esquema, www. o t.me
var memoLinkPattern = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://|\bwww\.|\bt\.me/`)

// snapshotIndex claves del snapshot para validar referencias y duplicados
type snapshotIndex struct {
	refs             map[string]map[string]bool
	actions          map[string]bool // tags de las acciones vigentes del catalogo
	actionTags       []string        // las mismas, en el orden del snapshot
	conditionsByID   map[string]SnapshotCondition
	pendingTheses    map[string]bool // tagAsset|tagAction de las tesis PENDING o PROCESSING
	pendingProposals map[string]bool // tagType|idCondition de las propuestas PENDING
}

func newSnapshotIndex(snapshot Snapshot) snapshotIndex {
	index := snapshotIndex{
		refs:             map[string]map[string]bool{},
		actions:          map[string]bool{},
		conditionsByID:   map[string]SnapshotCondition{},
		pendingTheses:    map[string]bool{},
		pendingProposals: map[string]bool{},
	}
	add := func(part string, key string) {
		if index.refs[part] == nil {
			index.refs[part] = map[string]bool{}
		}
		index.refs[part][key] = true
	}

	for _, asset := range snapshot.Assets {
		add(evidencePartAssets, asset.Tag)
	}
	for _, action := range snapshot.Actions {
		index.actions[action.Tag] = true
		index.actionTags = append(index.actionTags, action.Tag)
	}
	for _, condition := range snapshot.Conditions {
		add(evidencePartConditions, condition.Tag)
		index.conditionsByID[condition.ID] = condition
	}
	for _, trigger := range snapshot.Triggers {
		add(evidencePartTriggers, trigger.Tag)
	}
	for _, callback := range snapshot.Callbacks {
		add(evidencePartCallbacks, callback.ID)
	}
	for _, api := range snapshot.Apis {
		add(evidencePartApis, api.Tag)
	}
	for _, signal := range snapshot.Signals {
		add(evidencePartSignals, signal.TagCondition)
	}
	for _, performance := range snapshot.Performance {
		add(evidencePartPerformance, performance.TagTrigger)
	}
	for _, thesis := range snapshot.History.Theses {
		add(evidencePartHistoryTheses, thesis.ID)
		if thesis.TagStatus == cmm.AgentThesisStatusPending.Tag || thesis.TagStatus == cmm.AgentThesisStatusProcessing.Tag {
			index.pendingTheses[thesis.TagAsset+"|"+thesis.TagAction] = true
		}
	}
	for _, run := range snapshot.History.Runs {
		add(evidencePartHistoryRuns, run.ID)
	}
	for _, proposal := range snapshot.History.Proposals {
		add(evidencePartHistoryProposals, proposal.ID)
		if proposal.TagStatus == cmm.AgentProposalStatusPending.Tag && proposal.IDCondition != nil {
			index.pendingProposals[proposal.TagType+"|"+*proposal.IDCondition] = true
		}
	}
	return index
}

// ideaFields campos de una tesis o propuesta, vengan de un analista o del CEO
type ideaFields struct {
	Kind        string
	TagAsset    string
	TagAction   string
	IdCondition string
	Thesis      string
	Rationale   string
	Payload     map[string]any
}

// ValidateAnalystOutput revisa la salida de un analista contra su rol y el snapshot que recibio
func ValidateAnalystOutput(out AnalystOutput, role string, snapshot Snapshot) []string {
	problems := []string{}
	index := newSnapshotIndex(snapshot)

	if out.Role != role {
		problems = append(problems, fmt.Sprintf("role: %q, se esperaba %q", out.Role, role))
	}
	problems = append(problems, validateLength("summary", out.Summary, 1, MaxAnalystSummary)...)
	if len(out.Ideas) > MaxIdeasPerAnalyst {
		problems = append(problems, fmt.Sprintf("ideas: %d ideas, el maximo es %d", len(out.Ideas), MaxIdeasPerAnalyst))
	}

	theses := map[string]bool{}
	for i, idea := range out.Ideas {
		prefix := fmt.Sprintf("ideas[%d]", i)
		fields := ideaFields{
			Kind: idea.Kind, TagAsset: idea.TagAsset, TagAction: idea.TagAction,
			IdCondition: idea.IdCondition, Thesis: idea.Thesis, Rationale: idea.Rationale, Payload: idea.Payload,
		}
		problems = append(problems, validateLength(prefix+".title", idea.Title, MinTitleChars, MaxTitleChars)...)
		problems = append(problems, validateIdeaFields(prefix, fields, index)...)
		problems = append(problems, validateAnalystEvidence(prefix, idea.Evidence, WebSearchRoles[role], index)...)

		if idea.Confidence != ConfidenceLow && idea.Confidence != ConfidenceMedium && idea.Confidence != ConfidenceHigh {
			problems = append(problems, fmt.Sprintf("%s: confidence %q invalida", prefix, idea.Confidence))
		}
		if idea.Kind == IdeaKindThesis {
			key := idea.TagAsset + "|" + idea.TagAction
			if theses[key] {
				problems = append(problems, fmt.Sprintf("%s: otra idea ya es una tesis de %s %s, unelas", prefix, idea.TagAsset, idea.TagAction))
			}
			theses[key] = true
		}
	}
	return problems
}

// ValidateCeoOutput revisa la salida del CEO contra su entrada: cupos, reglas de las rutas de tesis y propuestas, y
// que cada idea de los analistas quede usada o descartada (una sola vez)
func ValidateCeoOutput(out CeoOutput, input CeoInput) []string {
	problems := []string{}
	index := newSnapshotIndex(input.Snapshot)

	problems = append(problems, validateLength("memo", out.Memo, MinCeoMemo, MaxCeoMemo)...)
	// El memo llega al super usuario por Telegram: no puede llevar enlaces que vengan de la web
	if link := memoLinkPattern.FindString(out.Memo); link != "" {
		problems = append(problems, fmt.Sprintf("memo: no puede llevar enlaces (%q)", link))
	}
	if len(out.Theses) > input.ThesesQuotaLeft {
		problems = append(problems, fmt.Sprintf("theses: %d tesis, el cupo que queda esta semana es %d", len(out.Theses), input.ThesesQuotaLeft))
	}
	if len(out.Proposals) > input.MaxProposals {
		problems = append(problems, fmt.Sprintf("proposals: %d propuestas, el maximo es %d", len(out.Proposals), input.MaxProposals))
	}

	ideaIDs := map[string]bool{}
	for _, report := range input.Analysts {
		for _, idea := range report.Ideas {
			ideaIDs[idea.ID] = true
		}
	}
	accounted := map[string]string{} // id de idea -> donde se uso o descarto

	theses := map[string]bool{}
	for i, thesis := range out.Theses {
		prefix := fmt.Sprintf("theses[%d]", i)
		fields := ideaFields{
			Kind: IdeaKindThesis, TagAsset: thesis.TagAsset, TagAction: thesis.TagAction,
			Thesis: thesis.Thesis, Rationale: thesis.Rationale,
		}
		problems = append(problems, validateIdeaFields(prefix, fields, index)...)
		problems = append(problems, validateProposedBy(prefix, thesis.ProposedBy)...)
		problems = append(problems, accountIdeas(prefix, thesis.SourceIdeas, ideaIDs, accounted)...)

		key := thesis.TagAsset + "|" + thesis.TagAction
		if theses[key] {
			problems = append(problems, fmt.Sprintf("%s: ya hay otra tesis de %s %s", prefix, thesis.TagAsset, thesis.TagAction))
		}
		theses[key] = true
	}

	for i, proposal := range out.Proposals {
		prefix := fmt.Sprintf("proposals[%d]", i)
		if _, ok := cmm.AgentProposalTypes[proposal.TagType]; !ok {
			problems = append(problems, fmt.Sprintf("%s: tagType %q no es un tipo de propuesta", prefix, proposal.TagType))
			continue
		}
		fields := ideaFields{
			Kind: proposal.TagType, IdCondition: proposal.IdCondition, Rationale: proposal.Rationale, Payload: proposal.Payload,
		}
		problems = append(problems, validateLength(prefix+".title", proposal.Title, MinTitleChars, MaxTitleChars)...)
		problems = append(problems, validateIdeaFields(prefix, fields, index)...)
		problems = append(problems, validateProposedBy(prefix, proposal.ProposedBy)...)
		problems = append(problems, accountIdeas(prefix, proposal.SourceIdeas, ideaIDs, accounted)...)

		if len(proposal.Evidence) == 0 || len(proposal.Evidence) > MaxCeoEvidence {
			problems = append(problems, fmt.Sprintf("%s: evidence debe tener entre 1 y %d elementos", prefix, MaxCeoEvidence))
		}
		for j, evidence := range proposal.Evidence {
			problems = append(problems, validateLength(fmt.Sprintf("%s.evidence[%d]", prefix, j), evidence, 1, MaxCeoEvidenceChars)...)
		}
	}

	for i, discard := range out.Discarded {
		prefix := fmt.Sprintf("discarded[%d]", i)
		problems = append(problems, accountIdeas(prefix, []string{discard.IdeaID}, ideaIDs, accounted)...)
		problems = append(problems, validateLength(prefix+".reason", discard.Reason, MinReasonChars, MaxReasonChars)...)
	}

	for _, report := range input.Analysts {
		for _, idea := range report.Ideas {
			if _, ok := accounted[idea.ID]; !ok {
				problems = append(problems, fmt.Sprintf("idea %s: no se uso ni se descarto", idea.ID))
			}
		}
	}
	return problems
}

// validateIdeaFields reglas de cada tipo de idea, las mismas que aplican las rutas de tesis y propuestas (el titulo lo
// revisa quien lo tiene: las ideas de los analistas y las propuestas del CEO)
func validateIdeaFields(prefix string, idea ideaFields, index snapshotIndex) []string {
	problems := []string{}
	problems = append(problems, validateLength(prefix+".rationale", idea.Rationale, MinRationaleChars, MaxRationaleChars)...)

	if idea.Kind == IdeaKindThesis {
		if !index.refs[evidencePartAssets][idea.TagAsset] {
			problems = append(problems, fmt.Sprintf("%s: el asset %q no existe en c-trd (para cubrir uno nuevo use PROPOSAL-ASSET)", prefix, idea.TagAsset))
		}
		if !index.actions[idea.TagAction] {
			problems = append(problems, fmt.Sprintf("%s: la accion %q no existe en c-trd, clasifique la tesis en una de las existentes: %s", prefix, idea.TagAction, strings.Join(index.actionTags, ", ")))
		}
		problems = append(problems, validateLength(prefix+".thesis", idea.Thesis, MinThesisChars, MaxThesisChars)...)
		if idea.IdCondition != "" || len(idea.Payload) > 0 {
			problems = append(problems, fmt.Sprintf("%s: una tesis no lleva idCondition ni payload", prefix))
		}
		if index.pendingTheses[idea.TagAsset+"|"+idea.TagAction] {
			problems = append(problems, fmt.Sprintf("%s: ya hay una tesis de %s %s en la cola", prefix, idea.TagAsset, idea.TagAction))
		}
		return problems
	}

	if _, ok := cmm.AgentProposalTypes[idea.Kind]; !ok {
		return append(problems, fmt.Sprintf("%s: kind %q invalido", prefix, idea.Kind))
	}
	if idea.TagAction != "" || idea.Thesis != "" {
		problems = append(problems, fmt.Sprintf("%s: una propuesta no lleva tagAction ni thesis", prefix))
	}
	if idea.Kind != cmm.AgentProposalTypeConditionAdjust.Tag && idea.Kind != cmm.AgentProposalTypeConditionRetire.Tag && idea.IdCondition != "" {
		problems = append(problems, fmt.Sprintf("%s: solo PROPOSAL-CONDITION-ADJUST y PROPOSAL-CONDITION-RETIRE llevan idCondition", prefix))
	}

	switch idea.Kind {
	case cmm.AgentProposalTypeAsset.Tag:
		tag, _ := idea.Payload["tag"].(string)
		if !assetTagPattern.MatchString(tag) {
			problems = append(problems, fmt.Sprintf("%s: payload.tag %q debe ser el tag del asset en mayusculas", prefix, tag))
		} else if index.refs[evidencePartAssets][tag] {
			problems = append(problems, fmt.Sprintf("%s: el asset %s ya existe en c-trd", prefix, tag))
		}
		problems = append(problems, requirePayloadStrings(prefix, idea.Payload, "name", "typeTag")...)

	case cmm.AgentProposalTypeConditionAdjust.Tag, cmm.AgentProposalTypeConditionRetire.Tag:
		condition, exists := index.conditionsByID[idea.IdCondition]
		if !exists {
			problems = append(problems, fmt.Sprintf("%s: idCondition %q no existe en el snapshot", prefix, idea.IdCondition))
			break
		}
		if condition.TagStatus != cmm.GenericStatusActive.Tag && condition.TagStatus != cmm.GenericStatusInactive.Tag {
			problems = append(problems, fmt.Sprintf("%s: la condicion %s esta en %s, solo se ajustan o retiran las activas o inactivas", prefix, condition.Tag, condition.TagStatus))
		}
		if index.pendingProposals[idea.Kind+"|"+idea.IdCondition] {
			problems = append(problems, fmt.Sprintf("%s: ya hay una propuesta %s pendiente para %s", prefix, idea.Kind, condition.Tag))
		}
		if idea.Kind == cmm.AgentProposalTypeConditionAdjust.Tag {
			problems = append(problems, validateAdjustPayload(prefix, idea.Payload, condition)...)
		}

	case cmm.AgentProposalTypeCallback.Tag:
		problems = append(problems, requirePayloadStrings(prefix, idea.Payload, "provider", "data", "rule")...)

	case cmm.AgentProposalTypeFeature.Tag:
		problems = append(problems, validateFeaturePayload(prefix, idea.Payload, index)...)
	}
	return problems
}

// validateFeaturePayload description, benefit y work son obligatorios. api, parameter y values van juntos y solo cuando
// la propuesta permite valores nuevos en el parametro de una API
func validateFeaturePayload(prefix string, payload map[string]any, index snapshotIndex) []string {
	problems := requirePayloadStrings(prefix, payload, "description", "benefit", "work")

	_, hasApi := payload["api"]
	_, hasParameter := payload["parameter"]
	_, hasValues := payload["values"]
	if !hasApi && !hasParameter && !hasValues {
		return problems
	}

	problems = append(problems, requirePayloadStrings(prefix, payload, "api", "parameter")...)
	api, _ := payload["api"].(string)
	if api != "" && !index.refs[evidencePartApis][api] {
		problems = append(problems, fmt.Sprintf("%s: payload.api %q no existe en el snapshot", prefix, api))
	}

	values, _ := payload["values"].([]any)
	if len(values) == 0 {
		return append(problems, fmt.Sprintf("%s: payload.values debe ser una lista con al menos un valor", prefix))
	}
	for i, item := range values {
		value, _ := item.(map[string]any)
		valuePrefix := fmt.Sprintf("%s: values[%d]", prefix, i)
		problems = append(problems, requirePayloadStrings(valuePrefix, value, "value", "meaning")...)
	}
	return problems
}

// validateAdjustPayload un ajuste cambia parametersCallback (solo parametros del callback de la condicion) y/o
// intervalSeconds (nunca por debajo de AgentMinIntervalSeconds)
func validateAdjustPayload(prefix string, payload map[string]any, condition SnapshotCondition) []string {
	problems := []string{}
	parameters, hasParameters := payload["parametersCallback"].(map[string]any)
	interval, hasInterval := payload["intervalSeconds"].(float64)
	if (!hasParameters || len(parameters) == 0) && !hasInterval {
		return append(problems, fmt.Sprintf("%s: el ajuste debe traer payload.parametersCallback y/o payload.intervalSeconds", prefix))
	}

	if hasInterval && interval < AgentMinIntervalSeconds {
		problems = append(problems, fmt.Sprintf("%s: payload.intervalSeconds=%v menor que %d", prefix, interval, AgentMinIntervalSeconds))
	}
	if !hasParameters {
		return problems
	}

	definition, exists := providers.FunctionRegistry[condition.CallbackFunction]
	if !exists {
		return append(problems, fmt.Sprintf("%s: la condicion %s no tiene callback, no se le pueden ajustar parametros", prefix, condition.Tag))
	}
	allowed := map[string]bool{}
	for _, parameter := range definition.Parameters {
		allowed[parameter.Name] = true
	}
	for name := range parameters {
		if !allowed[name] {
			problems = append(problems, fmt.Sprintf("%s: el callback %s no tiene el parametro %q", prefix, condition.CallbackFunction, name))
		}
	}
	return problems
}

// validateAnalystEvidence cada idea trae entre 1 y MaxEvidencePerIdea datos; los del snapshot deben existir y los de
// la web solo los puede citar un rol con WebSearch, con una URL https
func validateAnalystEvidence(prefix string, evidence []AnalystEvidence, webAllowed bool, index snapshotIndex) []string {
	problems := []string{}
	if len(evidence) == 0 || len(evidence) > MaxEvidencePerIdea {
		problems = append(problems, fmt.Sprintf("%s: evidence debe tener entre 1 y %d elementos", prefix, MaxEvidencePerIdea))
	}

	for i, item := range evidence {
		itemPrefix := fmt.Sprintf("%s.evidence[%d]", prefix, i)
		problems = append(problems, validateLength(itemPrefix+".fact", item.Fact, MinEvidenceFact, MaxEvidenceFact)...)
		problems = append(problems, validateLength(itemPrefix+".ref", item.Ref, 1, MaxEvidenceRefChars)...)

		switch item.Source {
		case EvidenceSourceSnapshot:
			part, key, found := strings.Cut(item.Ref, ":")
			keys, knownPart := index.refs[part]
			if !found || (!knownPart && !isEvidencePart(part)) {
				problems = append(problems, fmt.Sprintf("%s: ref %q debe ser <parte>:<clave> con una parte del snapshot", itemPrefix, item.Ref))
				continue
			}
			if !keys[key] {
				problems = append(problems, fmt.Sprintf("%s: %q no existe en el snapshot", itemPrefix, item.Ref))
			}

		case EvidenceSourceWeb:
			if !webAllowed {
				problems = append(problems, fmt.Sprintf("%s: este rol no puede citar la web, solo el snapshot", itemPrefix))
				continue
			}
			parsed, err := url.Parse(item.Ref)
			if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
				problems = append(problems, fmt.Sprintf("%s: ref %q debe ser una URL https", itemPrefix, item.Ref))
			}

		default:
			problems = append(problems, fmt.Sprintf("%s: source %q invalido", itemPrefix, item.Source))
		}
	}
	return problems
}

// isEvidencePart true si part es una parte del snapshot aunque venga vacia (sin claves que citar)
func isEvidencePart(part string) bool {
	switch part {
	case evidencePartAssets, evidencePartConditions, evidencePartTriggers, evidencePartCallbacks, evidencePartApis, evidencePartSignals, evidencePartPerformance,
		evidencePartHistoryTheses, evidencePartHistoryRuns, evidencePartHistoryProposals:
		return true
	}
	return false
}

// validateProposedBy roles que acepta proposedBy (el CTO tiene su propio flujo)
func validateProposedBy(prefix string, proposedBy string) []string {
	switch proposedBy {
	case RoleMacroeconomist, RoleTrendAnalyst, RoleFinancialAnalyst, RoleCeo:
		return []string{}
	}
	return []string{fmt.Sprintf("%s: proposedBy %q invalido", prefix, proposedBy)}
}

// accountIdeas marca las ideas usadas (o descartadas) por prefix: deben existir y aparecer una sola vez en la salida
func accountIdeas(prefix string, ids []string, ideaIDs map[string]bool, accounted map[string]string) []string {
	problems := []string{}
	if len(ids) == 0 {
		problems = append(problems, fmt.Sprintf("%s: sourceIdeas vacio", prefix))
	}
	for _, id := range ids {
		if !ideaIDs[id] {
			problems = append(problems, fmt.Sprintf("%s: la idea %q no existe", prefix, id))
			continue
		}
		if previous, used := accounted[id]; used {
			problems = append(problems, fmt.Sprintf("%s: la idea %s ya esta en %s", prefix, id, previous))
			continue
		}
		accounted[id] = prefix
	}
	return problems
}

// requirePayloadStrings el payload debe traer cada campo como texto no vacio
func requirePayloadStrings(prefix string, payload map[string]any, fields ...string) []string {
	problems := []string{}
	for _, field := range fields {
		value, _ := payload[field].(string)
		if strings.TrimSpace(value) == "" {
			problems = append(problems, fmt.Sprintf("%s: falta payload.%s", prefix, field))
		}
	}
	return problems
}

// validateLength largo en caracteres (runas) entre min y max
func validateLength(field string, value string, min int, max int) []string {
	length := utf8.RuneCountInString(strings.TrimSpace(value))
	if length < min || length > max {
		return []string{fmt.Sprintf("%s: %d caracteres, debe tener entre %d y %d", field, length, min, max)}
	}
	return []string{}
}
