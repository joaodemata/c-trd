package cronjobs

import (
	"c_trd/models"
	"c_trd/notifications"
	"c_trd/providers"
	"c_trd/services"
	"context"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	cmm "c_trd/common"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

// ConditionResult resultado de evaluar una condicion
type ConditionResult struct {
	Condition  models.ConditionsModelType
	ExecutedAt time.Time
	Evaluated  bool // true si la API y el callback respondieron correctamente
	Accepted   bool
	Value      float64    // Valor medido por el callback, solo si Evaluated
	AsOf       *time.Time // Fecha del dato segun el proveedor, nil si no la trae o no se evaluo
	// Tracking code del error que impidio evaluar la condicion, "" si se evaluo
	ErrorTrackingCode string
}

// ProcessConditions evalua las condiciones de tipo cronjob, actualiza su status, lo replica en las
// oportunidades en curso y pasa a ACTIVE las oportunidades con todas sus condiciones activas
func ProcessConditions() {
	// 0. Pasamos a inactivas las condiciones de webhook cuyo status activo vencio sin heartbeat. Va antes de la
	// sincronizacion y la activacion para que una condicion vencida no active oportunidades en este ciclo
	expiredWebhooks := expireWebhookConditions()

	// 1. Obtenemos las condiciones a evaluar
	// true si se guardo algun cambio de status en las condiciones de las oportunidades en curso
	conditionsChanged := expiredWebhooks > 0

	conditions, err := services.GetCronjobConditionsService()
	if !err.IsEmtpy() {
		log.Printf("Error obteniendo las condiciones: %v", err)
		return
	}

	if len(conditions) > 0 {
		// 2. Obtenemos los proveedores de las condiciones (secreto y hosts permitidos) antes de bloquear,
		// asi un fallo aqui no deja condiciones bloqueadas
		providerIDs := make([]primitive.ObjectID, len(conditions))
		for i, condition := range conditions {
			providerIDs[i] = condition.IDProvider
		}

		providersByID, err := services.GetProvidersByIDsService(providerIDs)
		if !err.IsEmtpy() {
			log.Printf("Error obteniendo los proveedores: %v", err)
			return
		}

		// 3. Bloqueamos las condiciones para que no se procesen dos veces
		ids := make([]primitive.ObjectID, len(conditions))
		for i, condition := range conditions {
			ids[i] = condition.ID
		}

		if err := services.LockConditionsService(ids); !err.IsEmtpy() {
			log.Printf("Error bloqueando las condiciones: %v", err)
			return
		}

		// 4. Evaluamos las condiciones con workers, con un tiempo maximo para todo el ciclo
		ctx, cancel := context.WithTimeout(context.Background(), cmm.ConditionEvaluationTimeout)
		results := EvaluateConditions(ctx, conditions, providersByID)
		cancel()

		// 5. Guardamos los resultados en lotes con BulkWrite
		conditionsChanged = persistConditionResults(results)
	}

	// 6. Corregimos las copias de las condiciones en las oportunidades en curso. Una oportunidad creada por el
	// hook mientras se guardaba un lote puede nacer con un status viejo que el paso 5 ya no le replica
	synced := syncOpportunitiesConditions()

	// 7. Activamos las oportunidades con todas sus condiciones activas. Se ejecuta siempre para
	// recuperar oportunidades que quedaron pendientes por un fallo en una ejecucion anterior
	activated := activateCompletedOpportunities()

	log.Printf("Condiciones procesadas: %d, condiciones de webhook vencidas: %d, oportunidades activadas: %d", len(conditions), expiredWebhooks, activated)

	// Un solo evento por ciclo, asi el frontend recarga el listado una vez
	if conditionsChanged || synced || activated > 0 {
		cmm.PublishEvent(cmm.Event{TypeEvent: cmm.EventOpportunitiesUpdated})
	}
}

// expireWebhookConditions pasa a inactivas las condiciones is_webhook_only activas cuyo vencimiento (next_execution_at)
// paso sin que el hook confirmara el status, y guarda una evaluacion fallida por cada una. Si falla se reintenta en el
// siguiente ciclo. Retorna cuantas se vencieron
func expireWebhookConditions() int {
	now := time.Now().UTC()

	conditions, err := services.GetExpiredWebhookConditionsService(now)
	if !err.IsEmtpy() {
		log.Printf("Error obteniendo las condiciones de webhook vencidas: %v", err)
		return 0
	}

	if len(conditions) == 0 {
		return 0
	}

	expirations := make([]services.WebhookConditionExpiration, 0, len(conditions))
	for _, condition := range conditions {
		result := NewExpiredWebhookResult(condition, now)

		evaluation, err := NewConditionEvaluation(result)
		if !err.IsEmtpy() {
			log.Printf("Error creando la evaluacion de la condicion de webhook %s, se vence en el siguiente ciclo: %v", condition.ID.Hex(), err)
			continue
		}

		expirations = append(expirations, services.WebhookConditionExpiration{IDCondition: condition.ID, Evaluation: evaluation})
	}

	expired, err := services.ExpireWebhookConditionsService(expirations, now)
	if !err.IsEmtpy() {
		log.Printf("Error venciendo las condiciones de webhook, se reintentara en el siguiente ciclo: %v", err)
		return 0
	}

	return expired
}

// NewExpiredWebhookResult resultado de una condicion is_webhook_only cuyo status vencio: no se evaluo y queda el
// tracking code del vencimiento, asi el historico distingue un vencimiento de un false enviado por el hook
func NewExpiredWebhookResult(condition models.ConditionsModelType, now time.Time) ConditionResult {
	errExpired := cmm.NewErrorHandler(fmt.Errorf("condition %s", condition.ID.Hex()), "El webhook no confirmo el status de la condicion antes de vencer", cmm.LevelWarning, "CJCHCE005")

	return ConditionResult{
		Condition:         condition,
		ExecutedAt:        now,
		Evaluated:         false,
		Accepted:          false,
		ErrorTrackingCode: errExpired.TrackingCode,
	}
}

// activateCompletedOpportunities pasa a ACTIVE las oportunidades con todas sus condiciones activas y guarda el precio
// de mercado de su asset. El precio se consulta una vez por asset; si falla la oportunidad se activa igual sin precio
func activateCompletedOpportunities() int64 {
	now := time.Now().UTC()

	opportunities, err := services.GetCompletedOpportunitiesService(now)
	if !err.IsEmtpy() {
		log.Printf("Error obteniendo las oportunidades por activar: %v", err)
		return 0
	}

	if len(opportunities) == 0 {
		return 0
	}

	ctx, cancel := context.WithTimeout(context.Background(), cmm.ActivationPricesTimeout)
	defer cancel()

	prices := make(map[primitive.ObjectID]*float64)
	activations := make([]services.OpportunityActivation, 0, len(opportunities))
	for _, opportunity := range opportunities {
		price, fetched := prices[opportunity.IDAsset]
		if !fetched {
			price = assetMarketPrice(ctx, opportunity.IDAsset)
			prices[opportunity.IDAsset] = price
		}

		activations = append(activations, services.OpportunityActivation{IDOpportunity: opportunity.ID, PriceActiveOpportunity: price})
	}

	activated, err := services.ActivateOpportunitiesService(activations, time.Now().UTC())
	if !err.IsEmtpy() {
		log.Printf("Error activando las oportunidades: %v", err)
		return 0
	}

	if activated > 0 {
		ids := make([]primitive.ObjectID, len(activations))
		for i, activation := range activations {
			ids[i] = activation.IDOpportunity
		}

		// En una go rutina, asi el ciclo de condiciones no espera a la base de datos para notificar
		go notifyActivatedOpportunities(ids)
	}

	return activated
}

// notifyActivatedOpportunities crea la notificacion de oportunidad activa para el dueño de las oportunidades de ids
// que ya estan activas (el filtro de activacion pudo descartar alguna). Si falla solo se registra en el log; la
// dedup_key evita notificar dos veces la misma activacion
func notifyActivatedOpportunities(ids []primitive.ObjectID) {
	opportunities, err := services.GetOpportunitiesByStatusService(ids, cmm.OpportunityStatusActive.Tag)
	if !err.IsEmtpy() {
		log.Printf("No se notificaron las oportunidades activadas: %v", err)
		return
	}

	ownerIDs := make([]primitive.ObjectID, len(opportunities))
	for i, opportunity := range opportunities {
		ownerIDs[i] = opportunity.IDUser
	}

	recipients, err := services.GetNotificationRecipientsService(ownerIDs)
	if !err.IsEmtpy() {
		log.Printf("No se notificaron las oportunidades activadas: %v", err)
		return
	}

	for _, opportunity := range opportunities {
		owner, isRecipient := recipients[opportunity.IDUser]
		if !isRecipient {
			log.Printf("No se notifico la oportunidad %s: el dueño no existe o esta inactivo", opportunity.ID.Hex())
			continue
		}

		notification, err := notifications.NewOpportunityNotification(opportunity, owner)
		if !err.IsEmtpy() {
			log.Printf("No se notifico la oportunidad %s: %v", opportunity.ID.Hex(), err)
			continue
		}

		if err := services.CreateNotificationService(notification); !err.IsEmtpy() {
			log.Printf("No se notifico la oportunidad %s: %v", opportunity.ID.Hex(), err)
		}
	}
}

// assetMarketPrice retorna el precio de mercado del asset o nil si no se pudo obtener
func assetMarketPrice(ctx context.Context, idAsset primitive.ObjectID) *float64 {
	price, err := services.GetAssetMarketPriceService(ctx, idAsset)
	if !err.IsEmtpy() {
		log.Printf("No se obtuvo el precio del asset %s, la oportunidad se actualiza sin precio: %v", idAsset.Hex(), err)
		return nil
	}

	return &price
}

// EvaluateConditions ejecuta las peticiones y callbacks de las condiciones con un pool de workers
func EvaluateConditions(ctx context.Context, conditions []models.ConditionsModelType, providersByID map[primitive.ObjectID]models.ProvidersModelType) []ConditionResult {
	results := make([]ConditionResult, len(conditions))
	jobs := make(chan int)
	var wg sync.WaitGroup

	workers := min(cmm.ConditionEvaluationWorkers, len(conditions))
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Cada worker escribe en un indice distinto, no hace falta mutex
			for i := range jobs {
				results[i] = EvaluateCondition(ctx, conditions[i], providersByID)
			}
		}()
	}

	for i := range conditions {
		jobs <- i
	}
	close(jobs)
	wg.Wait()

	return results
}

// EvaluateCondition ejecuta la peticion HTTP de la condicion y su callback
func EvaluateCondition(ctx context.Context, condition models.ConditionsModelType, providersByID map[primitive.ObjectID]models.ProvidersModelType) (result ConditionResult) {
	result = ConditionResult{Condition: condition, ExecutedAt: time.Now().UTC()}

	// Un panic en un callback no debe tumbar el cronjob ni dejar la condicion bloqueada
	defer func() {
		if r := recover(); r != nil {
			errPanic := cmm.NewErrorHandler(fmt.Errorf("condition %s: %v", condition.ID.Hex(), r), "Panic evaluando la condicion", cmm.LevelFatal, "CJCHCE003")
			result.Evaluated = false
			result.Accepted = false
			result.ErrorTrackingCode = errPanic.TrackingCode
		}
	}()

	// 1. Validamos que exista la peticion
	if condition.HttpRequest.URL == "" {
		errRequest := cmm.NewErrorHandler(fmt.Errorf("condition %s", condition.ID.Hex()), "La condicion no tiene peticion HTTP, se omite", cmm.LevelWarning, "CJCHCE001")
		result.ErrorTrackingCode = errRequest.TrackingCode
		return result
	}

	// 2. Buscamos el callback en el registro
	callbackName := condition.CallbackFunction
	callback, exists := providers.FunctionRegistry[callbackName]
	if !exists {
		errCallback := cmm.NewErrorHandler(fmt.Errorf("callback %q condition %s", callbackName, condition.ID.Hex()), "El callback no existe en FunctionRegistry", cmm.LevelError, "CJCHCE002")
		result.ErrorTrackingCode = errCallback.TrackingCode
		return result
	}

	// 3. Ejecutamos la peticion HTTP con las credenciales del proveedor. Si el proveedor no existe
	// las credenciales quedan vacias y una peticion con auth falla sin enviar nada
	provider := providersByID[condition.IDProvider]
	credentials := providers.RequestCredentials{SecretRef: provider.SecretRef, AllowedHosts: provider.AllowedHosts}

	responseBody, err := providers.ExecuteRequest(ctx, &condition.HttpRequest, credentials)
	if !err.IsEmtpy() {
		log.Printf("Error executing HTTP request for condition %s: %v", condition.ID.Hex(), err)
		result.ErrorTrackingCode = err.TrackingCode
		return result
	}

	// 4. Ejecutamos el callback
	callbackResult, err := callback.Fn(responseBody, condition.ParametersCallback)
	if !err.IsEmtpy() {
		log.Printf("Error executing callback '%s' for condition %s: %v", callbackName, condition.ID.Hex(), err)
		result.ErrorTrackingCode = err.TrackingCode
		return result
	}

	// 5. Validamos que el dato del proveedor no supere la antiguedad maxima del callback
	if err := ValidateDataAge(callback, callbackResult, result.ExecutedAt); !err.IsEmtpy() {
		log.Printf("Dato viejo en el callback '%s' para la condicion %s: %v", callbackName, condition.ID.Hex(), err)
		result.ErrorTrackingCode = err.TrackingCode
		return result
	}

	result.Evaluated = true
	result.Accepted = callbackResult.Accepted
	result.Value = callbackResult.Value
	result.AsOf = callbackResult.AsOf
	return result
}

// persistConditionResults guarda los resultados en lotes concurrentes limitados por un semaforo.
// Retorna true si algun lote guardado cambio el status de alguna condicion
func persistConditionResults(results []ConditionResult) bool {
	sem := make(chan struct{}, cmm.BulkWriteMaxWorkers)
	var wg sync.WaitGroup
	var changed atomic.Bool

	for i := 0; i < len(results); i += cmm.BulkWriteBatchSize {
		end := min(i+cmm.BulkWriteBatchSize, len(results))

		wg.Add(1)
		go func(batch []ConditionResult) {
			defer wg.Done()

			sem <- struct{}{}        // Adquirir token
			defer func() { <-sem }() // Liberar token

			batchChanged := persistConditionBatch(batch)
			if batchChanged {
				changed.Store(true)
			}
		}(results[i:end])
	}

	wg.Wait()
	return changed.Load()
}

// persistConditionBatch guarda el lote en una transaccion (oportunidades, condiciones y una evaluacion por resultado).
// Si la transaccion falla se hace rollback y solo se libera el lock, sin tocar next_execution_at,
// asi la siguiente ejecucion del cronjob vuelve a evaluar las condiciones del lote y guarda sus evaluaciones.
// Retorna true si se guardo algun cambio de status
func persistConditionBatch(batch []ConditionResult) bool {
	changes := make([]services.ConditionStatusChange, 0)
	updates := make([]services.ConditionExecutionUpdate, len(batch))
	evaluations := make([]models.ConditionEvaluationsModelType, 0, len(batch))

	for i, r := range batch {
		newStatus := NewConditionStatus(r)
		if newStatus != nil {
			changes = append(changes, services.ConditionStatusChange{IDCondition: r.Condition.ID, NewStatus: *newStatus})
		}

		updates[i] = services.ConditionExecutionUpdate{
			IDCondition:     r.Condition.ID,
			ExecutedAt:      r.ExecutedAt,
			NextExecutionAt: r.ExecutedAt.Add(ConditionInterval(r.Condition)),
			NewStatus:       newStatus,
			FailedAttempts:  NewFailedAttempts(r),
		}

		evaluation, err := NewConditionEvaluation(r)
		if !err.IsEmtpy() {
			log.Printf("Error creando la evaluacion de la condicion %s, se guarda el resto del lote: %v", r.Condition.ID.Hex(), err)
			continue
		}
		evaluations = append(evaluations, evaluation)
	}

	if err := services.SaveConditionResultsService(changes, updates, evaluations); !err.IsEmtpy() {
		log.Printf("Error guardando el lote de condiciones, se reintentara en el siguiente ciclo: %v", err)

		// Liberamos el lock para que las condiciones no queden bloqueadas
		ids := make([]primitive.ObjectID, len(batch))
		for i, r := range batch {
			ids[i] = r.Condition.ID
		}
		if err := services.UnlockConditionsService(ids); !err.IsEmtpy() {
			log.Printf("Error liberando el lock de las condiciones: %v", err)
		}
		return false
	}

	return len(changes) > 0
}

// NewConditionEvaluation crea la evaluacion (historico) del resultado de la condicion, incluso si no se pudo evaluar
func NewConditionEvaluation(r ConditionResult) (models.ConditionEvaluationsModelType, *cmm.ErrorHandler) {
	evaluationData := models.ConditionEvaluationData{
		Evaluated:         r.Evaluated,
		Result:            providers.CallbackResult{Accepted: r.Accepted, Value: r.Value, AsOf: r.AsOf},
		ExecutedAt:        r.ExecutedAt,
		ErrorTrackingCode: r.ErrorTrackingCode,
	}

	evaluation, err := models.NewConditionEvaluationModel(r.Condition, evaluationData)
	if !err.IsEmtpy() {
		return models.ConditionEvaluationsModelType{}, err
	}

	return evaluation, cmm.NewEmptyErrorHandler()
}

// ValidateDataAge retorna error si el AsOf del resultado es mas viejo que el MaxDataAge del callback. No valida si el
// callback no tiene limite (0) o si el resultado no trae AsOf
func ValidateDataAge(callback providers.CallbackDefinition, callbackResult providers.CallbackResult, executedAt time.Time) *cmm.ErrorHandler {
	if callback.MaxDataAge <= 0 || callbackResult.AsOf == nil {
		return cmm.NewEmptyErrorHandler()
	}

	dataAge := executedAt.Sub(*callbackResult.AsOf)
	if dataAge > callback.MaxDataAge {
		errAge := fmt.Errorf("callback %q: as_of %s, antiguedad %s, maximo %s", callback.ID, callbackResult.AsOf.Format(time.RFC3339), dataAge, callback.MaxDataAge)
		return cmm.NewErrorHandler(errAge, "El dato del proveedor supera la antiguedad maxima del callback", cmm.LevelWarning, "CJCHCE004")
	}

	return cmm.NewEmptyErrorHandler()
}

// NewFailedAttempts retorna el nuevo failed_attempts de la condicion: 0 si se evaluo, o el actual mas uno si fallo
func NewFailedAttempts(r ConditionResult) int {
	if r.Evaluated {
		return 0
	}

	return r.Condition.FailedAttempts + 1
}

// NewConditionStatus retorna el nuevo status de la condicion o nil si no cambia. Si no se pudo evaluar conserva el
// status, salvo que llegue a ConditionMaxConsecutiveFailures fallos seguidos: entonces pasa a INACTIVE
func NewConditionStatus(r ConditionResult) *cmm.CatalogStatus {
	if !r.Evaluated {
		inactive := cmm.GenericStatusInactive
		failedAttempts := NewFailedAttempts(r)
		if failedAttempts < cmm.ConditionMaxConsecutiveFailures || r.Condition.TagStatus == inactive.Tag {
			return nil
		}
		return &inactive
	}

	target := cmm.GenericStatusInactive
	if r.Accepted {
		target = cmm.GenericStatusActive
	}

	if r.Condition.TagStatus == target.Tag {
		return nil
	}

	return &target
}

// syncOpportunitiesConditions replica el status real de las condiciones en las oportunidades en curso que tengan
// una copia distinta. El hook de condiciones puede cambiar el status de una condicion is_webhook_only entre la
// lectura y la escritura; la copia queda vieja hasta el siguiente ciclo, que la corrige. Si falla se reintenta en el
// siguiente ciclo.
// Retorna true si se sincronizo alguna condicion
func syncOpportunitiesConditions() bool {
	opportunities, err := services.GetOngoingOpportunitiesConditionsService()
	if !err.IsEmtpy() {
		log.Printf("Error obteniendo las oportunidades en curso: %v", err)
		return false
	}

	idConditions := make([]primitive.ObjectID, 0)
	for _, opportunity := range opportunities {
		for _, condition := range opportunity.Conditions {
			idConditions = append(idConditions, condition.IDCondition)
		}
	}

	conditions, err := services.GetConditionsByIDsService(idConditions)
	if !err.IsEmtpy() {
		log.Printf("Error obteniendo las condiciones de las oportunidades en curso: %v", err)
		return false
	}

	changes := OutOfSyncConditions(opportunities, conditions)
	if len(changes) == 0 {
		return false
	}

	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	if err := services.UpdateOpportunitiesConditionsStatusService(ctx, changes); !err.IsEmtpy() {
		log.Printf("Error sincronizando las condiciones de las oportunidades: %v", err)
		return false
	}

	log.Printf("Condiciones sincronizadas en oportunidades en curso: %d", len(changes))
	return true
}

// OutOfSyncConditions retorna el status real de cada condicion que tiene una copia distinta en alguna oportunidad.
// Las condiciones que ya no existen (borradas) se ignoran. Cada condicion aparece una sola vez
func OutOfSyncConditions(opportunities []models.OpportunitiesModelType, conditions []models.ConditionsModelType) []services.ConditionStatusChange {
	current := make(map[primitive.ObjectID]models.ConditionsModelType, len(conditions))
	for _, condition := range conditions {
		current[condition.ID] = condition
	}

	changes := make([]services.ConditionStatusChange, 0)
	added := make(map[primitive.ObjectID]bool)
	for _, opportunity := range opportunities {
		for _, copied := range opportunity.Conditions {
			condition, exists := current[copied.IDCondition]
			if !exists || added[condition.ID] || copied.TagStatus == condition.TagStatus {
				continue
			}

			added[condition.ID] = true
			changes = append(changes, services.ConditionStatusChange{
				IDCondition: condition.ID,
				NewStatus:   cmm.CatalogStatus{ID: condition.IDStatus, Tag: condition.TagStatus, Name: condition.Status},
			})
		}
	}

	return changes
}

// ConditionInterval retorna el intervalo de ejecucion de la condicion
func ConditionInterval(condition models.ConditionsModelType) time.Duration {
	seconds := cmm.DefaultConditionIntervalSeconds
	if condition.IntervalSeconds != nil && *condition.IntervalSeconds > 0 {
		seconds = *condition.IntervalSeconds
	}

	return time.Duration(seconds) * time.Second
}
