package agents

import (
	"context"
	"encoding/json"
	"log"
	"math"
	"sort"
	"time"

	cmm "c_trd/common"
	"c_trd/models"
	"c_trd/providers"
)

// Snapshot semanal que leen los analistas y el CEO de la empresa de agentes (fase 0 del agent_runner). Se arma en Go,
// sin LLM, solo con la API de c-trd: no llama a ningun proveedor externo (las señales salen de las evaluaciones que
// ya guardo el cron)

// Ventanas de cada parte del snapshot, en dias
const (
	SnapshotSignalsDays     = 35  // cubre el valor de hace 30 dias de cada señal
	SnapshotPerformanceDays = 90  // oportunidades cerradas
	SnapshotHistoryDays     = 180 // tesis, corridas y propuestas: los rechazos deben seguir visibles varios meses
)

// SnapshotMaxBytes tamaño maximo del JSON del snapshot (~25k tokens) para que quepa en el prompt de claude -p
const SnapshotMaxBytes = 100_000

// Topes por parte antes de medir el tamaño y minimos que se conservan al recortar por tamaño
const (
	snapshotMaxSignals     = 150
	snapshotMaxPerformance = 100
	snapshotMaxHistory     = 60
	snapshotMinSignals     = 30
	snapshotMinPerformance = 20
	snapshotMinHistory     = 10
	snapshotDescriptionMax = 300
	// Las descripciones de los callbacks son largas y hay unos 60: basta con la primera parte
	snapshotCallbackDescriptionMax = 120
)

// snapshotOptionsFree parametro de una API sin lista de valores permitidos
const snapshotOptionsFree = "FREE"

// Partes del snapshot que pueden quedar recortadas (Snapshot.Truncated)
const (
	SnapshotPartSignals          = "signals"
	SnapshotPartPerformance      = "performance"
	SnapshotPartHistoryTheses    = "history.theses"
	SnapshotPartHistoryRuns      = "history.runs"
	SnapshotPartHistoryProposals = "history.proposals"
	// El snapshot sigue por encima de SnapshotMaxBytes con todas las partes en su minimo
	SnapshotPartOverBudget = "overBudget"
)

// SnapshotWindows ventanas usadas, en dias
type SnapshotWindows struct {
	Signals     int `json:"signals"`
	Performance int `json:"performance"`
	History     int `json:"history"`
}

// SnapshotAsset asset que cubre c-trd
type SnapshotAsset struct {
	Tag       string `json:"tag"`
	Name      string `json:"name"`
	TypeTag   string `json:"typeTag"`
	TagStatus string `json:"tagStatus"`
}

// Sentido de una accion (SnapshotAction.Direction)
const (
	SnapshotDirectionLong  = "LONG"
	SnapshotDirectionShort = "SHORT"
)

// SnapshotAction accion vigente del catalogo TYPE_ACTION. Las tesis solo pueden usar una de estas
type SnapshotAction struct {
	Tag         string `json:"tag"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Direction   string `json:"direction"`
}

// SnapshotCondition definicion de una condicion (sin la peticion HTTP ni el pine)
type SnapshotCondition struct {
	ID                 string         `json:"id"`
	Tag                string         `json:"tag"`
	Name               string         `json:"name"`
	Description        string         `json:"description"`
	Provider           string         `json:"provider"`
	TagTypeCondition   string         `json:"tagTypeCondition"`
	CallbackFunction   string         `json:"callbackFunction"`
	ParametersCallback map[string]any `json:"parametersCallback"`
	IsWebhookOnly      bool           `json:"isWebhookOnly"`
	IntervalSeconds    *int           `json:"intervalSeconds"`
	TagStatus          string         `json:"tagStatus"`
}

// SnapshotTrigger trigger activo (sin el pine)
type SnapshotTrigger struct {
	ID                string   `json:"id"`
	Tag               string   `json:"tag"`
	Name              string   `json:"name"`
	TagAsset          string   `json:"tagAsset"`
	TagAction         string   `json:"tagAction"`
	Timeframe         string   `json:"timeframe"`
	MaxCandlestickQty int      `json:"maxCandlestickQty"`
	IDConditions      []string `json:"idConditions"`
}

// SnapshotCallback callback registrado, para que los agentes no propongan uno que ya existe
type SnapshotCallback struct {
	ID             string   `json:"id"`
	Description    string   `json:"description"`
	ResponseFormat string   `json:"responseFormat"`
	Parameters     []string `json:"parameters"`
}

// SnapshotApi API activa y los valores que acepta cada parametro (ej: las series de FRED permitidas)
type SnapshotApi struct {
	Tag            string                 `json:"tag"`
	Name           string                 `json:"name"`
	ResponseFormat string                 `json:"responseFormat"`
	Parameters     []SnapshotApiParameter `json:"parameters"`
}

// SnapshotApiParameter allowed lista los valores permitidos; options dice si hay lista (STATIC), si la da otra API (API)
// o si el valor es libre (FREE)
type SnapshotApiParameter struct {
	Name    string   `json:"name"`
	Options string   `json:"options"`
	Allowed []string `json:"allowed"`
}

// Snapshot datos que reciben los agentes de la fase 0
type Snapshot struct {
	GeneratedAt time.Time                        `json:"generatedAt"`
	WindowsDays SnapshotWindows                  `json:"windowsDays"`
	Truncated   []string                         `json:"truncated"`
	Assets      []SnapshotAsset                  `json:"assets"`
	Actions     []SnapshotAction                 `json:"actions"`
	Conditions  []SnapshotCondition              `json:"conditions"`
	Triggers    []SnapshotTrigger                `json:"triggers"`
	Callbacks   []SnapshotCallback               `json:"callbacks"`
	Apis        []SnapshotApi                    `json:"apis"`
	Signals     []models.AgentSignalSummary      `json:"signals"`
	Performance []models.AgentTriggerPerformance `json:"performance"`
	History     models.AgentHistory              `json:"history"`
}

// BuildSnapshot arma el snapshot con la API de c-trd (9 a 11 peticiones) y lo recorta a SnapshotMaxBytes
func BuildSnapshot(ctx context.Context, client *CtrdClient, now time.Time) (Snapshot, *cmm.ErrorHandler) {
	assets, err := client.ListAssets(ctx)
	if !err.IsEmtpy() {
		return Snapshot{}, err
	}

	actions, err := client.ListCatalogs(ctx, cmm.CatalogTypeAction)
	if !err.IsEmtpy() {
		return Snapshot{}, err
	}

	conditions, err := client.ListConditions(ctx)
	if !err.IsEmtpy() {
		return Snapshot{}, err
	}

	triggers, err := client.ListActiveTriggers(ctx)
	if !err.IsEmtpy() {
		return Snapshot{}, err
	}

	apis, err := client.ListApis(ctx)
	if !err.IsEmtpy() {
		return Snapshot{}, err
	}

	signals, err := client.ListAgentSignals(ctx, SnapshotSignalsDays)
	if !err.IsEmtpy() {
		return Snapshot{}, err
	}

	performance, err := client.ListAgentPerformance(ctx, SnapshotPerformanceDays)
	if !err.IsEmtpy() {
		return Snapshot{}, err
	}

	history, err := client.ListAgentHistory(ctx, SnapshotHistoryDays)
	if !err.IsEmtpy() {
		return Snapshot{}, err
	}

	snapshot := Snapshot{
		GeneratedAt: now.UTC(),
		WindowsDays: SnapshotWindows{Signals: SnapshotSignalsDays, Performance: SnapshotPerformanceDays, History: SnapshotHistoryDays},
		Truncated:   []string{},
		Assets:      NewSnapshotAssets(assets),
		Actions:     NewSnapshotActions(actions),
		Conditions:  NewSnapshotConditions(conditions),
		Triggers:    NewSnapshotTriggers(triggers),
		Callbacks:   NewSnapshotCallbacks(),
		Apis:        NewSnapshotApis(apis),
		Signals:     signals,
		Performance: performance,
		History:     history,
	}
	return TrimSnapshot(snapshot, SnapshotMaxBytes), cmm.NewEmptyErrorHandler()
}

// NewSnapshotAssets assets compactos, ordenados por tag
func NewSnapshotAssets(assets []models.AssetsModelType) []SnapshotAsset {
	result := make([]SnapshotAsset, 0, len(assets))
	for _, asset := range assets {
		result = append(result, SnapshotAsset{Tag: asset.Tag, Name: asset.Name, TypeTag: asset.TypeTag, TagStatus: asset.TagStatus})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Tag < result[j].Tag })
	return result
}

// NewSnapshotActions acciones vigentes del catalogo con su sentido, ordenadas por tag. Una sin sentido conocido
// (cmm.ActionIsLong) no se ofrece: sus triggers no se podrian simular
func NewSnapshotActions(actions []models.CatalogsModelType) []SnapshotAction {
	result := make([]SnapshotAction, 0, len(actions))
	for _, action := range actions {
		isLong, known := cmm.ActionIsLong[action.Tag]
		if !known {
			log.Printf("[AGENTS] Snapshot: la accion %q del catalogo no tiene un sentido conocido, no se ofrece a los agentes", action.Tag)
			continue
		}
		direction := SnapshotDirectionShort
		if isLong {
			direction = SnapshotDirectionLong
		}
		result = append(result, SnapshotAction{
			Tag: action.Tag, Name: action.Name, Description: truncateRunes(action.Description, snapshotDescriptionMax), Direction: direction,
		})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Tag < result[j].Tag })
	return result
}

// NewSnapshotConditions condiciones compactas sin las eliminadas (STATUS-DEAD). Se conservan las no aprobadas y las
// pendientes para que los agentes no vuelvan a proponerlas. Ordenadas por estado y tag
func NewSnapshotConditions(conditions []models.ConditionsModelType) []SnapshotCondition {
	result := make([]SnapshotCondition, 0, len(conditions))
	for _, condition := range conditions {
		if condition.TagStatus == cmm.GenericStatusDead.Tag {
			continue
		}
		parameters := condition.ParametersCallback
		if parameters == nil {
			parameters = map[string]any{}
		}
		result = append(result, SnapshotCondition{
			ID:                 condition.ID.Hex(),
			Tag:                condition.Tag,
			Name:               condition.Name,
			Description:        truncateRunes(condition.Description, snapshotDescriptionMax),
			Provider:           condition.NameProvider,
			TagTypeCondition:   condition.TagTypeCondition,
			CallbackFunction:   condition.CallbackFunction,
			ParametersCallback: parameters,
			IsWebhookOnly:      condition.IsWebhookOnly,
			IntervalSeconds:    condition.IntervalSeconds,
			TagStatus:          condition.TagStatus,
		})
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].TagStatus != result[j].TagStatus {
			return result[i].TagStatus < result[j].TagStatus
		}
		return result[i].Tag < result[j].Tag
	})
	return result
}

// NewSnapshotTriggers triggers compactos (sin el pine), ordenados por tag
func NewSnapshotTriggers(triggers []models.TriggersModelType) []SnapshotTrigger {
	result := make([]SnapshotTrigger, 0, len(triggers))
	for _, trigger := range triggers {
		idConditions := make([]string, 0, len(trigger.Conditions))
		for _, condition := range trigger.Conditions {
			idConditions = append(idConditions, condition.IDCondition.Hex())
		}
		result = append(result, SnapshotTrigger{
			ID:                trigger.ID.Hex(),
			Tag:               trigger.Tag,
			Name:              trigger.Name,
			TagAsset:          trigger.TagAsset,
			TagAction:         trigger.TagAction,
			Timeframe:         trigger.TagCandlestickTimeframe,
			MaxCandlestickQty: trigger.MaxCandlestickQty,
			IDConditions:      idConditions,
		})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Tag < result[j].Tag })
	return result
}

// NewSnapshotCallbacks callbacks registrados, ordenados por id. Salen del registro del binario, no de la API
func NewSnapshotCallbacks() []SnapshotCallback {
	result := make([]SnapshotCallback, 0, len(providers.FunctionRegistry))
	for id, definition := range providers.FunctionRegistry {
		parameters := make([]string, 0, len(definition.Parameters))
		for _, parameter := range definition.Parameters {
			parameters = append(parameters, parameter.Name)
		}
		result = append(result, SnapshotCallback{
			ID:             id,
			Description:    truncateRunes(definition.Description, snapshotCallbackDescriptionMax),
			ResponseFormat: definition.ResponseFormat,
			Parameters:     parameters,
		})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result
}

// NewSnapshotApis APIs activas compactas, ordenadas por tag
func NewSnapshotApis(apis []models.ApisModelType) []SnapshotApi {
	result := make([]SnapshotApi, 0, len(apis))
	for _, api := range apis {
		parameters := make([]SnapshotApiParameter, 0, len(api.Parameters))
		for _, parameter := range api.Parameters {
			item := SnapshotApiParameter{Name: parameter.Name, Options: snapshotOptionsFree, Allowed: []string{}}
			if parameter.Options != nil {
				item.Options = parameter.Options.Source
				for _, option := range parameter.Options.Values {
					item.Allowed = append(item.Allowed, option.Value)
				}
			}
			parameters = append(parameters, item)
		}
		result = append(result, SnapshotApi{Tag: api.Tag, Name: api.Name, ResponseFormat: api.ResponseFormat, Parameters: parameters})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Tag < result[j].Tag })
	return result
}

// TrimSnapshot aplica los topes de cada parte y, si el JSON supera maxBytes, quita elementos del final de cada parte
// (lo menos util) hasta que quepa, en este orden: corridas, tesis, señales, rendimiento y propuestas (los motivos de
// rechazo son lo ultimo que se pierde). Assets, acciones, condiciones, triggers, callbacks y APIs no se recortan. Las partes recortadas quedan en
// Truncated, y overBudget si con todo en su minimo sigue sin caber
func TrimSnapshot(snapshot Snapshot, maxBytes int) Snapshot {
	truncated := map[string]bool{}
	for _, part := range snapshot.Truncated {
		truncated[part] = true
	}

	// Primero las señales con valor; las que nunca se evaluaron bien son las primeras en salir
	signals := make([]models.AgentSignalSummary, len(snapshot.Signals))
	copy(signals, snapshot.Signals)
	sort.SliceStable(signals, func(i, j int) bool { return signals[i].Value != nil && signals[j].Value == nil })
	snapshot.Signals = signals

	snapshot.Signals = capList(snapshot.Signals, snapshotMaxSignals, SnapshotPartSignals, truncated)
	snapshot.Performance = capList(snapshot.Performance, snapshotMaxPerformance, SnapshotPartPerformance, truncated)
	snapshot.History.Theses = capList(snapshot.History.Theses, snapshotMaxHistory, SnapshotPartHistoryTheses, truncated)
	snapshot.History.Runs = capList(snapshot.History.Runs, snapshotMaxHistory, SnapshotPartHistoryRuns, truncated)
	snapshot.History.Proposals = capList(snapshot.History.Proposals, snapshotMaxHistory, SnapshotPartHistoryProposals, truncated)

	fits := func() bool { return snapshotSize(snapshot) <= maxBytes }
	for !fits() && len(snapshot.History.Runs) > snapshotMinHistory {
		snapshot.History.Runs = dropLast(snapshot.History.Runs, SnapshotPartHistoryRuns, truncated)
	}
	for !fits() && len(snapshot.History.Theses) > snapshotMinHistory {
		snapshot.History.Theses = dropLast(snapshot.History.Theses, SnapshotPartHistoryTheses, truncated)
	}
	for !fits() && len(snapshot.Signals) > snapshotMinSignals {
		snapshot.Signals = dropLast(snapshot.Signals, SnapshotPartSignals, truncated)
	}
	for !fits() && len(snapshot.Performance) > snapshotMinPerformance {
		snapshot.Performance = dropLast(snapshot.Performance, SnapshotPartPerformance, truncated)
	}
	for !fits() && len(snapshot.History.Proposals) > snapshotMinHistory {
		snapshot.History.Proposals = dropLast(snapshot.History.Proposals, SnapshotPartHistoryProposals, truncated)
	}
	if !fits() {
		truncated[SnapshotPartOverBudget] = true
	}

	snapshot.Truncated = make([]string, 0, len(truncated))
	for part := range truncated {
		snapshot.Truncated = append(snapshot.Truncated, part)
	}
	sort.Strings(snapshot.Truncated)
	return snapshot
}

// capList deja los primeros max elementos y marca la parte si sobraban
func capList[T any](items []T, max int, part string, truncated map[string]bool) []T {
	if len(items) <= max {
		return items
	}
	truncated[part] = true
	return items[:max]
}

// dropLast quita el ultimo elemento y marca la parte como recortada
func dropLast[T any](items []T, part string, truncated map[string]bool) []T {
	truncated[part] = true
	return items[:len(items)-1]
}

// snapshotSize tamaño del JSON del snapshot; si no se puede serializar se trata como infinito
func snapshotSize(snapshot Snapshot) int {
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		return math.MaxInt
	}
	return len(encoded)
}

// truncateRunes corta el texto a max caracteres (runas, no bytes, para no partir tildes ni eñes)
func truncateRunes(text string, max int) string {
	runes := []rune(text)
	if len(runes) <= max {
		return text
	}
	return string(runes[:max]) + "..."
}
