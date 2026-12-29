package data_validates

import (
	"c_trd/backtest"
	cmm "c_trd/common"
	fv "c_trd/format_validates"
	"c_trd/models"
	"c_trd/providers"
	"c_trd/services"
	"fmt"
	"net/http"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

// GoogleTrendsUploadDataValidate valida que el asset exista y que el CSV sea un export valido de Google Trends
func GoogleTrendsUploadDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.GoogleTrendsUploadFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR001", nil, err)
			return
		}

		file, err := cmm.GetFromRequestContext[*cmm.UploadedFile](r, "file")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR004", nil, err)
			return
		}

		asset, err := validateAssetExists(payload.IdAsset)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		// Se parsea antes de guardar para no reemplazar un archivo valido por uno invalido
		series, err := services.ParseGoogleTrendsCSVService(file.Content, time.Now().UTC())
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, cmm.NewEmptyErrorHandler())
			return
		}

		r = cmm.SetInRequestContext(r, "idAsset", asset.ID)
		r = cmm.SetInRequestContext(r, "trendsSeries", &series)
		next.ServeHTTP(w, r)
	})
}

// GoogleTrendsSeriesDataValidate valida que el asset exista
func GoogleTrendsSeriesDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.GoogleTrendsSeriesFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR002", nil, err)
			return
		}

		asset, err := validateAssetExists(payload.IdAsset)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		r = cmm.SetInRequestContext(r, "idAsset", asset.ID)
		next.ServeHTTP(w, r)
	})
}

// CreateTriggerDataValidate valida que el tag no este en uso y que el asset, la accion, la temporalidad
// y las condiciones existan. Deja en el contexto los documentos que el controller copia al trigger
func CreateTriggerDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.CreateTriggerFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR005", nil, err)
			return
		}

		// El tag es unico entre los triggers no borrados
		existing, err := services.GetTriggerByTagService(payload.Tag)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if !existing.ID.IsZero() {
			res.Error("FAIL", "Ya existe un trigger con el tag enviado", "DVOPR006", payload.Tag, cmm.NewEmptyErrorHandler())
			return
		}

		references, err := validateTriggerReferences(payload.IdAsset, payload.IdAction, payload.IdCandlestickTimeframe, payload.Conditions)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		r = cmm.SetInRequestContext(r, "asset", &references.asset)
		r = cmm.SetInRequestContext(r, "action", &references.action)
		r = cmm.SetInRequestContext(r, "timeframe", &references.timeframe)
		r = cmm.SetInRequestContext(r, "conditions", references.conditions)
		next.ServeHTTP(w, r)
	})
}

// UpdateTriggerDataValidate valida que el trigger a reemplazar exista, que el tag no lo use otro trigger y que el
// asset, la accion, la temporalidad y las condiciones existan. Deja en el contexto el trigger anterior y los
// documentos que el controller copia al trigger nuevo
func UpdateTriggerDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.UpdateTriggerFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR017", nil, err)
			return
		}

		idTrigger, err := cmm.ParseHexToObjectId(payload.IdTrigger)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		previousTrigger, err := services.GetTriggerService(idTrigger)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if previousTrigger.ID.IsZero() {
			res.Error("FAIL", "El trigger enviado no existe", "DVOPR018", payload.IdTrigger, cmm.NewEmptyErrorHandler())
			return
		}
		// La version nueva nace activa: actualizarlo no puede saltarse las validaciones de revivirlo
		if previousTrigger.TagStatus == cmm.GenericStatusDead.Tag {
			res.Error("FAIL", "El trigger esta eliminado, revivalo antes de actualizarlo", "DVOPR089", payload.IdTrigger, cmm.NewEmptyErrorHandler())
			return
		}

		// El tag puede ser el mismo del trigger anterior, que se borra en la misma transaccion
		existing, err := services.GetTriggerByTagService(payload.Tag)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if !existing.ID.IsZero() && existing.ID != previousTrigger.ID {
			res.Error("FAIL", "Ya existe un trigger con el tag enviado", "DVOPR019", payload.Tag, cmm.NewEmptyErrorHandler())
			return
		}

		references, err := validateTriggerReferences(payload.IdAsset, payload.IdAction, payload.IdCandlestickTimeframe, payload.Conditions)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		r = cmm.SetInRequestContext(r, "previousTrigger", &previousTrigger)
		r = cmm.SetInRequestContext(r, "asset", &references.asset)
		r = cmm.SetInRequestContext(r, "action", &references.action)
		r = cmm.SetInRequestContext(r, "timeframe", &references.timeframe)
		r = cmm.SetInRequestContext(r, "conditions", references.conditions)
		next.ServeHTTP(w, r)
	})
}

// triggerReferences documentos que el controller copia al trigger
type triggerReferences struct {
	asset      models.AssetsModelType
	action     models.CatalogsModelType
	timeframe  models.CatalogsModelType
	conditions []models.ConditionsModelType
}

// validateTriggerReferences valida que el asset, la accion, la temporalidad y las condiciones del trigger existan, que
// ninguna condicion este rechazada y que puedan cumplirse a la vez. El middleware responde el error retornado
func validateTriggerReferences(idAsset string, idAction string, idTimeframe string, idConditions []string) (triggerReferences, *cmm.ErrorHandler) {
	var references triggerReferences

	asset, err := validateAssetExists(idAsset)
	if !err.IsEmtpy() {
		return references, err
	}

	action, err := findCatalog(idAction, cmm.CatalogTypeAction)
	if !err.IsEmtpy() {
		return references, err
	}
	if action.ID.IsZero() {
		return references, cmm.NewErrorHandler(fmt.Errorf("action %s", idAction), fmt.Sprintf("La accion enviada no existe: %s", idAction), cmm.LevelError, "DVOPR007")
	}

	timeframe, err := findCatalog(idTimeframe, cmm.CatalogTypeCandleStick)
	if !err.IsEmtpy() {
		return references, err
	}
	if timeframe.ID.IsZero() {
		return references, cmm.NewErrorHandler(fmt.Errorf("timeframe %s", idTimeframe), fmt.Sprintf("La temporalidad enviada no existe: %s", idTimeframe), cmm.LevelError, "DVOPR008")
	}

	// Sin una duracion conocida no se puede calcular la expiracion de las oportunidades
	if !cmm.IsKnownTimeframeTag(timeframe.Tag) {
		return references, cmm.NewErrorHandler(fmt.Errorf("timeframe tag %s", timeframe.Tag), fmt.Sprintf("La temporalidad enviada no tiene una duracion de vela valida: %s", timeframe.Tag), cmm.LevelError, "DVOPR009")
	}

	conditions, err := validateConditionsExist(idConditions)
	if !err.IsEmtpy() {
		return references, err
	}

	// Una condicion rechazada o eliminada nunca se evalua: el trigger nunca pasaria a ACTIVE
	unusable := []string{}
	for _, condition := range conditions {
		if models.IsConditionUnusable(condition.TagStatus) {
			unusable = append(unusable, condition.ID.Hex())
		}
	}
	if len(unusable) > 0 {
		return references, cmm.NewErrorHandler(fmt.Errorf("unusable %v", unusable), "Las condiciones enviadas no fueron aprobadas o estan eliminadas: "+strings.Join(unusable, ", "), cmm.LevelError, "DVOPR043")
	}

	// Condiciones que no pueden cumplirse a la vez: la oportunidad nunca pasaria a ACTIVE
	incompatible := services.FindIncompatibleConditionsService(conditions)
	if len(incompatible) > 0 {
		return references, cmm.NewErrorHandler(fmt.Errorf("incompatible conditions"), "Las condiciones enviadas no pueden cumplirse a la vez: "+strings.Join(incompatible, "; "), cmm.LevelError, "DVOPR025")
	}

	references = triggerReferences{asset: asset, action: action, timeframe: timeframe, conditions: conditions}
	return references, cmm.NewEmptyErrorHandler()
}

// findCatalog busca el catalogo del tipo indicado. Retorna los errores de parseo o de base de datos; si no existe
// retorna el catalogo vacio sin error y cada middleware responde con su propio tracking code
func findCatalog(idCatalogHex string, typeCatalog string) (models.CatalogsModelType, *cmm.ErrorHandler) {
	idCatalog, err := cmm.ParseHexToObjectId(idCatalogHex)
	if !err.IsEmtpy() {
		return models.CatalogsModelType{}, err
	}

	return services.GetCatalogService(idCatalog, typeCatalog)
}

// validateConditionsExist busca las condiciones y retorna error si alguna no existe. Se retornan en el mismo orden en
// que fueron enviadas
func validateConditionsExist(idConditionsHex []string) ([]models.ConditionsModelType, *cmm.ErrorHandler) {
	ids := make([]primitive.ObjectID, 0, len(idConditionsHex))
	for _, idHex := range idConditionsHex {
		id, err := cmm.ParseHexToObjectId(idHex)
		if !err.IsEmtpy() {
			return []models.ConditionsModelType{}, err
		}
		ids = append(ids, id)
	}

	found, err := services.GetConditionsByIDsService(ids)
	if !err.IsEmtpy() {
		return []models.ConditionsModelType{}, err
	}

	byID := make(map[primitive.ObjectID]models.ConditionsModelType, len(found))
	for _, condition := range found {
		byID[condition.ID] = condition
	}

	conditions := make([]models.ConditionsModelType, 0, len(ids))
	missing := []string{}
	for _, id := range ids {
		condition, exists := byID[id]
		if !exists {
			missing = append(missing, id.Hex())
			continue
		}
		conditions = append(conditions, condition)
	}

	if len(missing) > 0 {
		return []models.ConditionsModelType{}, cmm.NewErrorHandler(fmt.Errorf("missing conditions %v", missing), "Las condiciones enviadas no existen: "+strings.Join(missing, ", "), cmm.LevelError, "DVOPR010")
	}

	return conditions, cmm.NewEmptyErrorHandler()
}

// validateAssetExists busca el asset. Retorna error si el id no es valido, si falla la base de datos o si no existe
func validateAssetExists(idAssetHex string) (models.AssetsModelType, *cmm.ErrorHandler) {
	idAsset, err := cmm.ParseHexToObjectId(idAssetHex)
	if !err.IsEmtpy() {
		return models.AssetsModelType{}, err
	}

	asset, err := services.GetAssetService(idAsset)
	if !err.IsEmtpy() {
		return asset, err
	}

	if asset.ID.IsZero() {
		return asset, cmm.NewErrorHandler(fmt.Errorf("asset %s", idAssetHex), fmt.Sprintf("El asset enviado no existe: %s", idAssetHex), cmm.LevelError, "DVOPR003")
	}

	return asset, cmm.NewEmptyErrorHandler()
}

// CreateConditionDataValidate valida que la API este activa, que su proveedor exista y que el callback lea el formato
// de respuesta de la API. Construye la peticion con los parametros enviados y valida que pueda enviarse al proveedor.
// Deja en el contexto el tipo de condicion, la API, el proveedor, la peticion y los parametros del callback
func CreateConditionDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.CreateConditionFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR011", nil, err)
			return
		}

		// El tag es unico entre las condiciones no borradas
		existing, err := services.GetConditionByTagService(payload.Tag)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if !existing.ID.IsZero() {
			res.Error("FAIL", "Ya existe una condicion con el tag enviado", "DVOPR020", payload.Tag, cmm.NewEmptyErrorHandler())
			return
		}

		idTypeCondition, err := cmm.ParseHexToObjectId(payload.IdTypeCondition)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		typeCondition, err := services.GetCatalogService(idTypeCondition, cmm.CatalogTypeCondition)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if typeCondition.ID.IsZero() {
			res.Error("FAIL", "El tipo de condicion enviado no existe", "DVOPR021", payload.IdTypeCondition, cmm.NewEmptyErrorHandler())
			return
		}

		// Condicion de webhook: no tiene API, proveedor ni callback que validar
		if payload.IsWebhookOnly {
			r = cmm.SetInRequestContext(r, "typeCondition", &typeCondition)
			next.ServeHTTP(w, r)
			return
		}

		idApi, err := cmm.ParseHexToObjectId(payload.IdApi)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		api, err := services.GetActiveApiService(idApi)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if api.ID.IsZero() {
			res.Error("FAIL", "La API enviada no existe o no esta activa", "DVOPR012", payload.IdApi, cmm.NewEmptyErrorHandler())
			return
		}

		providersByID, err := services.GetProvidersByIDsService([]primitive.ObjectID{api.IDProvider})
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		provider, exists := providersByID[api.IDProvider]
		if !exists {
			res.Error("FAIL", "El proveedor de la API no existe", "DVOPR013", api.IDProvider.Hex(), cmm.NewEmptyErrorHandler())
			return
		}

		callback, exists := providers.FunctionRegistry[payload.CallbackFunction]
		if !exists {
			res.Error("FAIL", "El callback enviado no existe", "DVOPR015", payload.CallbackFunction, cmm.NewEmptyErrorHandler())
			return
		}
		if callback.ResponseFormat != api.ResponseFormat {
			res.Error("FAIL", "El callback enviado no procesa el formato de respuesta de la API", "DVOPR016", map[string]string{
				"callbackFormat": callback.ResponseFormat,
				"apiFormat":      api.ResponseFormat,
			}, cmm.NewEmptyErrorHandler())
			return
		}

		parametersCallback, err := services.BuildConditionCallbackParametersService(callback, payload.ParametersCallback)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		httpRequest, err := services.BuildConditionHTTPRequestService(api, payload.Parameters)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		credentials := providers.RequestCredentials{SecretRef: provider.SecretRef, AllowedHosts: provider.AllowedHosts}
		if err := providers.ValidateRequestTarget(&httpRequest, credentials); !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		r = cmm.SetInRequestContext(r, "typeCondition", &typeCondition)
		r = cmm.SetInRequestContext(r, "parametersCallback", parametersCallback)
		r = cmm.SetInRequestContext(r, "api", &api)
		r = cmm.SetInRequestContext(r, "provider", &provider)
		r = cmm.SetInRequestContext(r, "httpRequest", &httpRequest)
		next.ServeHTTP(w, r)
	})
}

// VisibilityDataValidate valida que la visibilidad exista en el catalogo TYPE_VISIBILITY, que allowedUsers corresponda
// a la visibilidad (solo la lista blanca tiene usuarios) y que esos usuarios existan y esten activos. Va despues de
// fv.VisibilityFormatValidate y deja la visibilidad en el contexto (visibility)
func VisibilityDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.VisibilityFormat](r, "visibilityPayload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR024", nil, err)
			return
		}

		idTypeVisibility, err := cmm.ParseHexToObjectId(payload.IdTypeVisibility)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		catalog, err := services.GetCatalogService(idTypeVisibility, cmm.CatalogTypeVisibility)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if catalog.ID.IsZero() {
			res.Error("FAIL", "La visibilidad enviada no existe", "DVOPR022", payload.IdTypeVisibility, cmm.NewEmptyErrorHandler())
			return
		}

		allowedUsers, err := cmm.ParseHexListToObjectIds(payload.AllowedUsers)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		visibility, err := models.NewRecordVisibilityData(catalog, allowedUsers)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, catalog.Tag, err)
			return
		}

		users, err := services.GetActiveUsersByIDsService(allowedUsers)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		// allowedUsers no tiene repetidos (format validate), si falta alguno no existe o esta inactivo
		missing := models.MissingUsers(allowedUsers, users)
		if len(missing) > 0 {
			res.Error("FAIL", "Los usuarios de allowedUsers no existen o estan inactivos", "DVOPR023", missing, cmm.NewEmptyErrorHandler())
			return
		}

		r = cmm.SetInRequestContext(r, "visibility", &visibility)
		next.ServeHTTP(w, r)
	})
}

// ---------- Agentes ----------

// CreateAgentThesisDataValidate valida que el asset y la accion existan. Deja en el contexto el asset y la accion
func CreateAgentThesisDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.CreateAgentThesisFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR026", nil, err)
			return
		}

		asset, err := validateAssetExists(payload.IdAsset)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		action, err := findCatalog(payload.IdAction, cmm.CatalogTypeAction)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if action.ID.IsZero() {
			res.Error("FAIL", "La accion enviada no existe", "DVOPR027", payload.IdAction, cmm.NewEmptyErrorHandler())
			return
		}

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR090", nil, err)
			return
		}

		// Solo la empresa de agentes envia el razonamiento y el rol que la propuso
		isAgent := models.IsAgentOwner(authSession.RecordOwnerData)
		if !isAgent && (payload.Rationale != "" || payload.ProposedBy != "") {
			res.Error("FAIL", "rationale y proposedBy solo los envia el usuario agente", "DVOPR091", nil, cmm.NewEmptyErrorHandler())
			return
		}
		if isAgent && (payload.Rationale == "" || payload.ProposedBy == "") {
			res.Error("FAIL", "El usuario agente debe enviar rationale y proposedBy", "DVOPR092", nil, cmm.NewEmptyErrorHandler())
			return
		}

		// Cupo semanal de tesis de la empresa de agentes
		if isAgent {
			since := time.Now().UTC().Add(-cmm.AgentThesesQuotaWindow)
			created, err := services.CountAgentThesesByOwnerSinceService(authSession.IDUser, since)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}
			if created >= cmm.AgentThesesPerWeekByAgent {
				res.Error("FAIL", "El usuario agente ya completo su cupo semanal de tesis", "DVOPR093", created, cmm.NewEmptyErrorHandler())
				return
			}
		}

		r = cmm.SetInRequestContext(r, "asset", &asset)
		r = cmm.SetInRequestContext(r, "action", &action)
		next.ServeHTTP(w, r)
	})
}

// DeleteAgentThesisDataValidate valida que la tesis exista y siga pendiente. Deja la tesis en el contexto (thesis)
func DeleteAgentThesisDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.DeleteAgentThesisFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR028", nil, err)
			return
		}

		idThesis, err := cmm.ParseHexToObjectId(payload.IdThesis)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		thesis, err := services.GetAgentThesisService(idThesis)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if thesis.ID.IsZero() {
			res.Error("FAIL", "La tesis enviada no existe", "DVOPR029", payload.IdThesis, cmm.NewEmptyErrorHandler())
			return
		}
		if thesis.TagStatus != cmm.AgentThesisStatusPending.Tag {
			res.Error("FAIL", "Solo se pueden borrar tesis pendientes", "DVOPR030", thesis.TagStatus, cmm.NewEmptyErrorHandler())
			return
		}

		r = cmm.SetInRequestContext(r, "thesis", &thesis)
		next.ServeHTTP(w, r)
	})
}

// agentRunStatusByTag status de cierre de una corrida que acepta FinishAgentRunFormat
var agentRunStatusByTag = map[string]cmm.CatalogStatus{
	cmm.AgentRunStatusSuccess.Tag:    cmm.AgentRunStatusSuccess,
	cmm.AgentRunStatusNeedsInput.Tag: cmm.AgentRunStatusNeedsInput,
	cmm.AgentRunStatusFailed.Tag:     cmm.AgentRunStatusFailed,
}

// FinishAgentRunDataValidate valida que la corrida exista, siga en ejecucion y sea del usuario de la sesion. Deja en el
// contexto el cierre listo para el servicio (runFinish)
func FinishAgentRunDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.FinishAgentRunFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR031", nil, err)
			return
		}

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR032", nil, err)
			return
		}

		idRun, err := cmm.ParseHexToObjectId(payload.IdRun)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		run, err := services.GetAgentRunService(idRun)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if run.ID.IsZero() {
			res.Error("FAIL", "La corrida enviada no existe", "DVOPR033", payload.IdRun, cmm.NewEmptyErrorHandler())
			return
		}
		if run.TagStatus != cmm.AgentRunStatusRunning.Tag {
			res.Error("FAIL", "La corrida ya fue cerrada", "DVOPR034", run.TagStatus, cmm.NewEmptyErrorHandler())
			return
		}
		if run.IDUser != authSession.IDUser {
			res.Error("FAIL", "La corrida pertenece a otro usuario", "DVOPR035", payload.IdRun, cmm.NewEmptyErrorHandler())
			return
		}

		idConditions := make([]primitive.ObjectID, 0, len(payload.Conditions))
		for _, idHex := range payload.Conditions {
			id, err := cmm.ParseHexToObjectId(idHex)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}
			idConditions = append(idConditions, id)
		}

		var idTrigger *primitive.ObjectID
		if payload.IdTrigger != "" {
			id, err := cmm.ParseHexToObjectId(payload.IdTrigger)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}
			idTrigger = &id
		}

		var runError *string
		if payload.Error != "" {
			runError = &payload.Error
		}

		finish := services.AgentRunFinish{
			IDRun:        run.ID,
			IDThesis:     run.IDThesis,
			Status:       agentRunStatusByTag[payload.TagStatus],
			Steps:        agentRunSteps(payload.Steps, time.Now().UTC()),
			IDConditions: idConditions,
			IDTrigger:    idTrigger,
			Error:        runError,
			Requeue:      payload.Requeue,
		}

		r = cmm.SetInRequestContext(r, "runFinish", &finish)
		next.ServeHTTP(w, r)
	})
}

// agentRunSteps pasos del runner como se guardan en la corrida: output y problems nunca quedan en null
func agentRunSteps(payloadSteps []fv.AgentRunStepFormat, now time.Time) []models.AgentRunStep {
	steps := make([]models.AgentRunStep, 0, len(payloadSteps))
	for _, step := range payloadSteps {
		output := step.Output
		if output == nil {
			output = map[string]any{}
		}
		problems := step.Problems
		if problems == nil {
			problems = []string{}
		}
		steps = append(steps, models.AgentRunStep{Agent: step.Agent, Attempt: step.Attempt, Output: output, Problems: problems, CreatedAt: now})
	}
	return steps
}

// JudgeAgentTriggerDataValidate valida el veredicto del Financial Judge: el trigger espera al agente financiero y la
// corrida que apunta a el es del usuario de la sesion. Con CHANGES_REQUESTED el trigger corregido debe existir, ser de
// ese usuario y esperar al agente financiero; con otra decision no se envia. Deja el veredicto en el contexto (judgement)
func JudgeAgentTriggerDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.JudgeAgentTriggerFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR102", nil, err)
			return
		}

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR103", nil, err)
			return
		}

		idTrigger, err := cmm.ParseHexToObjectId(payload.IdTrigger)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		trigger, err := services.GetTriggerService(idTrigger)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if trigger.ID.IsZero() {
			res.Error("FAIL", "El trigger enviado no existe", "DVOPR104", payload.IdTrigger, cmm.NewEmptyErrorHandler())
			return
		}
		if trigger.TagStatus != cmm.GenericStatusPendingFinancialAgent.Tag {
			res.Error("FAIL", "El trigger no espera al agente financiero", "DVOPR105", trigger.TagStatus, cmm.NewEmptyErrorHandler())
			return
		}

		run, err := services.GetAgentRunByTriggerService(idTrigger)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if run.ID.IsZero() {
			res.Error("FAIL", "El trigger no tiene una corrida de los agentes", "DVOPR106", payload.IdTrigger, cmm.NewEmptyErrorHandler())
			return
		}
		if run.IDUser != authSession.IDUser {
			res.Error("FAIL", "La corrida del trigger pertenece a otro usuario", "DVOPR107", run.ID.Hex(), cmm.NewEmptyErrorHandler())
			return
		}

		changesRequested := payload.Decision == cmm.AgentJudgeDecisionChangesRequested
		if changesRequested && payload.IdNewTrigger == "" {
			res.Error("FAIL", "Con CHANGES_REQUESTED se debe enviar idNewTrigger", "DVOPR108", nil, cmm.NewEmptyErrorHandler())
			return
		}
		// conditions tambien con REJECTED: una correccion fallida pudo crear condiciones y quedan en la corrida
		approved := payload.Decision == cmm.AgentJudgeDecisionApproved
		if (!changesRequested && payload.IdNewTrigger != "") || (approved && len(payload.Conditions) > 0) {
			res.Error("FAIL", "idNewTrigger solo se envia con CHANGES_REQUESTED y conditions no se envia con APPROVED", "DVOPR109", payload.Decision, cmm.NewEmptyErrorHandler())
			return
		}

		var idNewTrigger *primitive.ObjectID
		if changesRequested {
			id, err := cmm.ParseHexToObjectId(payload.IdNewTrigger)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}

			newTrigger, err := services.GetTriggerService(id)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}
			valid := !newTrigger.ID.IsZero() && newTrigger.ID != idTrigger && newTrigger.IDUser == authSession.IDUser &&
				newTrigger.TagStatus == cmm.GenericStatusPendingFinancialAgent.Tag
			if !valid {
				res.Error("FAIL", "El trigger corregido no existe, no es del usuario o no espera al agente financiero", "DVOPR110", payload.IdNewTrigger, cmm.NewEmptyErrorHandler())
				return
			}
			idNewTrigger = &id
		}

		idConditions := make([]primitive.ObjectID, 0, len(payload.Conditions))
		for _, idHex := range payload.Conditions {
			id, err := cmm.ParseHexToObjectId(idHex)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}
			idConditions = append(idConditions, id)
		}

		now := time.Now().UTC()
		var review *models.AgentRunReview
		if payload.Decision != cmm.AgentJudgeDecisionApproved {
			judgeReview, err := models.NewAgentRunReview(models.AgentRunReviewEntityTrigger, idTrigger, fv.ReviewDecisionReject, "Financial Judge ("+payload.Decision+"): "+payload.Comment, now)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}
			review = &judgeReview
		}

		judgement := services.AgentTriggerJudgement{
			IDRun:        run.ID,
			IDTrigger:    idTrigger,
			Decision:     payload.Decision,
			Steps:        agentRunSteps(payload.Steps, now),
			Review:       review,
			IDNewTrigger: idNewTrigger,
			IDConditions: idConditions,
		}

		r = cmm.SetInRequestContext(r, "judgement", &judgement)
		next.ServeHTTP(w, r)
	})
}

// ReviewConditionDataValidate valida que la condicion exista y este pendiente de aprobacion. Solo se rechaza si ningun
// trigger la usa (hay que rechazar primero el trigger). Deja la condicion en el contexto (condition)
func ReviewConditionDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.ReviewConditionFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR036", nil, err)
			return
		}

		idCondition, err := cmm.ParseHexToObjectId(payload.IdCondition)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		found, err := services.GetConditionsByIDsService([]primitive.ObjectID{idCondition})
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if len(found) == 0 {
			res.Error("FAIL", "La condicion enviada no existe", "DVOPR037", payload.IdCondition, cmm.NewEmptyErrorHandler())
			return
		}
		condition := found[0]
		if condition.TagStatus != cmm.GenericStatusPendingForApprove.Tag {
			res.Error("FAIL", "La condicion no esta pendiente de aprobacion", "DVOPR038", condition.TagStatus, cmm.NewEmptyErrorHandler())
			return
		}

		if payload.Decision == fv.ReviewDecisionReject {
			triggers, err := services.CountTriggersByConditionService(condition.ID)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}
			if triggers > 0 {
				res.Error("FAIL", "La condicion la usa un trigger, rechace primero el trigger", "DVOPR039", triggers, cmm.NewEmptyErrorHandler())
				return
			}
		}

		r = cmm.SetInRequestContext(r, "condition", &condition)
		next.ServeHTTP(w, r)
	})
}

// ReviewTriggerDataValidate valida que el trigger exista y este pendiente de aprobacion. Deja el trigger en el contexto
// (trigger)
func ReviewTriggerDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.ReviewTriggerFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR040", nil, err)
			return
		}

		idTrigger, err := cmm.ParseHexToObjectId(payload.IdTrigger)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		trigger, err := services.GetTriggerService(idTrigger)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if trigger.ID.IsZero() {
			res.Error("FAIL", "El trigger enviado no existe", "DVOPR041", payload.IdTrigger, cmm.NewEmptyErrorHandler())
			return
		}
		// El super usuario puede revisarlo tambien antes del veredicto del Financial Judge
		if !models.IsTriggerPendingReview(trigger.TagStatus) {
			res.Error("FAIL", "El trigger no esta pendiente de aprobacion", "DVOPR042", trigger.TagStatus, cmm.NewEmptyErrorHandler())
			return
		}

		// Aprobado con una condicion rechazada nunca pasaria a ACTIVE: hay que rechazarlo o crear otro trigger
		if payload.Decision == fv.ReviewDecisionApprove {
			idConditions := make([]primitive.ObjectID, 0, len(trigger.Conditions))
			for _, condition := range trigger.Conditions {
				idConditions = append(idConditions, condition.IDCondition)
			}

			conditions, err := services.GetConditionsByIDsService(idConditions)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}

			unusable := []string{}
			for _, condition := range conditions {
				if models.IsConditionUnusable(condition.TagStatus) {
					unusable = append(unusable, condition.ID.Hex())
				}
			}
			if len(unusable) > 0 {
				res.Error("FAIL", "El trigger usa condiciones no aprobadas o eliminadas", "DVOPR044", unusable, cmm.NewEmptyErrorHandler())
				return
			}
		}

		r = cmm.SetInRequestContext(r, "trigger", &trigger)
		next.ServeHTTP(w, r)
	})
}

// ---------- Propuestas de la empresa de agentes ----------

// CreateAgentProposalDataValidate valida la condicion de las propuestas que la ajustan o la retiran: es obligatoria,
// debe existir y estar activa o inactiva. Los otros tipos no llevan condicion. Deja en el contexto la condicion
// (proposalCondition), nil si el tipo no la usa
func CreateAgentProposalDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.CreateAgentProposalFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR094", nil, err)
			return
		}

		if !models.IsConditionProposal(payload.TagType) {
			if payload.IdCondition != "" {
				res.Error("FAIL", "Solo las propuestas de ajustar o retirar una condicion llevan idCondition", "DVOPR095", payload.TagType, cmm.NewEmptyErrorHandler())
				return
			}

			var noCondition *primitive.ObjectID
			r = cmm.SetInRequestContext(r, "proposalCondition", noCondition)
			next.ServeHTTP(w, r)
			return
		}

		if payload.IdCondition == "" {
			res.Error("FAIL", "La propuesta debe indicar la condicion (idCondition)", "DVOPR096", payload.TagType, cmm.NewEmptyErrorHandler())
			return
		}

		idCondition, err := cmm.ParseHexToObjectId(payload.IdCondition)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		found, err := services.GetConditionsByIDsService([]primitive.ObjectID{idCondition})
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if len(found) == 0 {
			res.Error("FAIL", "La condicion enviada no existe", "DVOPR097", payload.IdCondition, cmm.NewEmptyErrorHandler())
			return
		}
		tagStatus := found[0].TagStatus
		if tagStatus != cmm.GenericStatusActive.Tag && tagStatus != cmm.GenericStatusInactive.Tag {
			res.Error("FAIL", "Solo se puede proponer ajustar o retirar una condicion activa o inactiva", "DVOPR098", tagStatus, cmm.NewEmptyErrorHandler())
			return
		}

		r = cmm.SetInRequestContext(r, "proposalCondition", &idCondition)
		next.ServeHTTP(w, r)
	})
}

// ReviewAgentProposalDataValidate valida que la propuesta exista y este pendiente. Deja la propuesta en el contexto
// (proposal)
func ReviewAgentProposalDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.ReviewAgentProposalFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR099", nil, err)
			return
		}

		idProposal, err := cmm.ParseHexToObjectId(payload.IdProposal)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		proposal, err := services.GetAgentProposalService(idProposal)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if proposal.ID.IsZero() {
			res.Error("FAIL", "La propuesta enviada no existe", "DVOPR100", payload.IdProposal, cmm.NewEmptyErrorHandler())
			return
		}
		if proposal.TagStatus != cmm.AgentProposalStatusPending.Tag {
			res.Error("FAIL", "La propuesta no esta pendiente de revision", "DVOPR101", proposal.TagStatus, cmm.NewEmptyErrorHandler())
			return
		}

		r = cmm.SetInRequestContext(r, "proposal", &proposal)
		next.ServeHTTP(w, r)
	})
}

// ---------- Eliminar y revivir ----------

// isDeletableStatus solo se eliminan condiciones y triggers activos o inactivos: los pendientes y rechazados se
// manejan con la revision
func isDeletableStatus(tagStatus string) bool {
	return tagStatus == cmm.GenericStatusActive.Tag || tagStatus == cmm.GenericStatusInactive.Tag
}

// DeleteConditionDataValidate valida que la condicion exista y este activa o inactiva. Deja la condicion en el
// contexto (condition)
func DeleteConditionDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.DeleteConditionFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR075", nil, err)
			return
		}

		idCondition, err := cmm.ParseHexToObjectId(payload.IdCondition)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		found, err := services.GetConditionsByIDsService([]primitive.ObjectID{idCondition})
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if len(found) == 0 {
			res.Error("FAIL", "La condicion enviada no existe", "DVOPR076", payload.IdCondition, cmm.NewEmptyErrorHandler())
			return
		}
		condition := found[0]
		if !isDeletableStatus(condition.TagStatus) {
			res.Error("FAIL", "Solo se pueden eliminar condiciones activas o inactivas", "DVOPR077", condition.TagStatus, cmm.NewEmptyErrorHandler())
			return
		}

		r = cmm.SetInRequestContext(r, "condition", &condition)
		next.ServeHTTP(w, r)
	})
}

// ReviveConditionDataValidate valida que la condicion exista y este eliminada. Deja la condicion en el contexto
// (condition)
func ReviveConditionDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.ReviveConditionFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR078", nil, err)
			return
		}

		idCondition, err := cmm.ParseHexToObjectId(payload.IdCondition)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		found, err := services.GetConditionsByIDsService([]primitive.ObjectID{idCondition})
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if len(found) == 0 {
			res.Error("FAIL", "La condicion enviada no existe", "DVOPR079", payload.IdCondition, cmm.NewEmptyErrorHandler())
			return
		}
		condition := found[0]
		if condition.TagStatus != cmm.GenericStatusDead.Tag {
			res.Error("FAIL", "La condicion no esta eliminada", "DVOPR080", condition.TagStatus, cmm.NewEmptyErrorHandler())
			return
		}

		r = cmm.SetInRequestContext(r, "condition", &condition)
		next.ServeHTTP(w, r)
	})
}

// DeleteTriggerDataValidate valida que el trigger exista (version vigente) y este activo o inactivo. Deja el trigger en
// el contexto (trigger)
func DeleteTriggerDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.DeleteTriggerFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR081", nil, err)
			return
		}

		idTrigger, err := cmm.ParseHexToObjectId(payload.IdTrigger)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		trigger, err := services.GetTriggerService(idTrigger)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if trigger.ID.IsZero() {
			res.Error("FAIL", "El trigger enviado no existe", "DVOPR082", payload.IdTrigger, cmm.NewEmptyErrorHandler())
			return
		}
		if !isDeletableStatus(trigger.TagStatus) {
			res.Error("FAIL", "Solo se pueden eliminar triggers activos o inactivos", "DVOPR083", trigger.TagStatus, cmm.NewEmptyErrorHandler())
			return
		}

		r = cmm.SetInRequestContext(r, "trigger", &trigger)
		next.ServeHTTP(w, r)
	})
}

// ReviveTriggerDataValidate valida que el trigger exista y este eliminado, y que todas sus condiciones existan y
// esten aprobadas y vivas (si no, nunca pasaria a ACTIVE). Deja el trigger en el contexto (trigger)
func ReviveTriggerDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.ReviveTriggerFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR084", nil, err)
			return
		}

		idTrigger, err := cmm.ParseHexToObjectId(payload.IdTrigger)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		trigger, err := services.GetTriggerService(idTrigger)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if trigger.ID.IsZero() {
			res.Error("FAIL", "El trigger enviado no existe", "DVOPR085", payload.IdTrigger, cmm.NewEmptyErrorHandler())
			return
		}
		if trigger.TagStatus != cmm.GenericStatusDead.Tag {
			res.Error("FAIL", "El trigger no esta eliminado", "DVOPR086", trigger.TagStatus, cmm.NewEmptyErrorHandler())
			return
		}

		idConditions := make([]primitive.ObjectID, 0, len(trigger.Conditions))
		for _, condition := range trigger.Conditions {
			idConditions = append(idConditions, condition.IDCondition)
		}

		conditions, err := services.GetConditionsByIDsService(idConditions)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if len(conditions) != len(idConditions) {
			res.Error("FAIL", "Alguna condicion del trigger ya no existe", "DVOPR087", payload.IdTrigger, cmm.NewEmptyErrorHandler())
			return
		}

		// Pendientes, rechazadas o eliminadas: hay que revivirlas o crear otro trigger
		notReady := []string{}
		for _, condition := range conditions {
			if models.IsConditionUnusable(condition.TagStatus) || condition.TagStatus == cmm.GenericStatusPendingForApprove.Tag {
				notReady = append(notReady, condition.ID.Hex())
			}
		}
		if len(notReady) > 0 {
			res.Error("FAIL", "El trigger usa condiciones eliminadas, no aprobadas o pendientes de aprobacion. Revivalas primero", "DVOPR088", notReady, cmm.NewEmptyErrorHandler())
			return
		}

		r = cmm.SetInRequestContext(r, "trigger", &trigger)
		next.ServeHTTP(w, r)
	})
}

// ---------- Portfolio ----------

// portfolioTransactionReferences datos que referencia una transaccion del portfolio. El asset y la oportunidad quedan
// vacios (ID cero) si no se enviaron
type portfolioTransactionReferences struct {
	typeTransaction models.CatalogsModelType
	asset           models.AssetsModelType
	opportunity     models.OpportunitiesModelType
}

// validatePortfolioTransactionReferences valida que el tipo de transaccion exista y, si se enviaron, el asset y la
// oportunidad. La oportunidad debe ser visible para el usuario, estar activa o finalizada y ser del mismo asset
func validatePortfolioTransactionReferences(idUser primitive.ObjectID, idTypeTransaction string, idAsset string, idOpportunity string) (portfolioTransactionReferences, *cmm.ErrorHandler) {
	var references portfolioTransactionReferences

	typeTransaction, err := findCatalog(idTypeTransaction, cmm.CatalogTypeTransaction)
	if !err.IsEmtpy() {
		return references, err
	}
	if typeTransaction.ID.IsZero() {
		return references, cmm.NewErrorHandler(fmt.Errorf("type_transaction %s", idTypeTransaction), "El tipo de transaccion enviado no existe", cmm.LevelError, "DVOPR045")
	}
	references.typeTransaction = typeTransaction

	if idAsset != "" {
		asset, err := validateAssetExists(idAsset)
		if !err.IsEmtpy() {
			return references, err
		}
		references.asset = asset
	}

	if idOpportunity == "" {
		return references, cmm.NewEmptyErrorHandler()
	}

	idOpportunityParsed, err := cmm.ParseHexToObjectId(idOpportunity)
	if !err.IsEmtpy() {
		return references, err
	}

	opportunity, err := services.GetVisibleOpportunityService(idOpportunityParsed, idUser)
	if !err.IsEmtpy() {
		return references, err
	}
	if opportunity.ID.IsZero() {
		return references, cmm.NewErrorHandler(fmt.Errorf("opportunity %s", idOpportunity), "La oportunidad enviada no existe", cmm.LevelError, "DVOPR046")
	}

	linkable := opportunity.TagStatus == cmm.OpportunityStatusActive.Tag || opportunity.TagStatus == cmm.OpportunityStatusFinished.Tag
	if !linkable {
		return references, cmm.NewErrorHandler(fmt.Errorf("opportunity %s status %s", idOpportunity, opportunity.TagStatus), "Solo se pueden ligar transacciones a oportunidades activas o finalizadas", cmm.LevelError, "DVOPR047")
	}
	if !references.asset.ID.IsZero() && opportunity.IDAsset != references.asset.ID {
		return references, cmm.NewErrorHandler(fmt.Errorf("opportunity asset %s transaction asset %s", opportunity.IDAsset.Hex(), references.asset.ID.Hex()), "La oportunidad es de otro asset: "+opportunity.TagAsset, cmm.LevelError, "DVOPR048")
	}
	references.opportunity = opportunity

	return references, cmm.NewEmptyErrorHandler()
}

// CreatePortfolioDataValidate valida que el usuario no tenga otro portfolio con el mismo tag
func CreatePortfolioDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.CreatePortfolioFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR049", nil, err)
			return
		}

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR050", nil, err)
			return
		}

		existing, err := services.GetPortfolioByTagService(payload.Tag, authSession.IDUser)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if !existing.ID.IsZero() {
			res.Error("FAIL", "Ya tiene un portfolio con ese tag", "DVOPR051", payload.Tag, cmm.NewEmptyErrorHandler())
			return
		}

		next.ServeHTTP(w, r)
	})
}

// UpdatePortfolioDataValidate valida que el portfolio sea del usuario y que el tag no lo use otro de sus portfolios.
// Deja el portfolio en el contexto (portfolio)
func UpdatePortfolioDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.UpdatePortfolioFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR052", nil, err)
			return
		}

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR053", nil, err)
			return
		}

		idPortfolio, err := cmm.ParseHexToObjectId(payload.IdPortfolio)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		portfolio, err := services.GetPortfolioService(idPortfolio, authSession.IDUser)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if portfolio.ID.IsZero() {
			res.Error("FAIL", "El portfolio enviado no existe", "DVOPR054", payload.IdPortfolio, cmm.NewEmptyErrorHandler())
			return
		}

		existing, err := services.GetPortfolioByTagService(payload.Tag, authSession.IDUser)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if !existing.ID.IsZero() && existing.ID != portfolio.ID {
			res.Error("FAIL", "Ya tiene otro portfolio con ese tag", "DVOPR055", payload.Tag, cmm.NewEmptyErrorHandler())
			return
		}

		r = cmm.SetInRequestContext(r, "portfolio", &portfolio)
		next.ServeHTTP(w, r)
	})
}

// DeletePortfolioDataValidate valida que el portfolio sea del usuario. Deja el portfolio en el contexto (portfolio)
func DeletePortfolioDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.DeletePortfolioFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR056", nil, err)
			return
		}

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR057", nil, err)
			return
		}

		idPortfolio, err := cmm.ParseHexToObjectId(payload.IdPortfolio)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		portfolio, err := services.GetPortfolioService(idPortfolio, authSession.IDUser)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if portfolio.ID.IsZero() {
			res.Error("FAIL", "El portfolio enviado no existe", "DVOPR058", payload.IdPortfolio, cmm.NewEmptyErrorHandler())
			return
		}

		r = cmm.SetInRequestContext(r, "portfolio", &portfolio)
		next.ServeHTTP(w, r)
	})
}

// CreatePortfolioTransactionDataValidate valida que el portfolio sea del usuario y las referencias de la transaccion.
// Deja en el contexto portfolio, typeTransaction, asset y opportunity (estos dos con ID cero si no se enviaron)
func CreatePortfolioTransactionDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.CreatePortfolioTransactionFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR059", nil, err)
			return
		}

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR060", nil, err)
			return
		}

		idPortfolio, err := cmm.ParseHexToObjectId(payload.IdPortfolio)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		portfolio, err := services.GetPortfolioService(idPortfolio, authSession.IDUser)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if portfolio.ID.IsZero() {
			res.Error("FAIL", "El portfolio enviado no existe", "DVOPR061", payload.IdPortfolio, cmm.NewEmptyErrorHandler())
			return
		}

		references, err := validatePortfolioTransactionReferences(authSession.IDUser, payload.IdTypeTransaction, payload.IdAsset, payload.IdOpportunity)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		r = cmm.SetInRequestContext(r, "portfolio", &portfolio)
		r = cmm.SetInRequestContext(r, "typeTransaction", &references.typeTransaction)
		r = cmm.SetInRequestContext(r, "asset", &references.asset)
		r = cmm.SetInRequestContext(r, "opportunity", &references.opportunity)
		next.ServeHTTP(w, r)
	})
}

// UpdatePortfolioTransactionDataValidate valida que la transaccion sea del usuario y sus nuevas referencias. Deja en el
// contexto transaction, typeTransaction, asset y opportunity (estos dos con ID cero si no se enviaron)
func UpdatePortfolioTransactionDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.UpdatePortfolioTransactionFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR062", nil, err)
			return
		}

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR063", nil, err)
			return
		}

		idTransaction, err := cmm.ParseHexToObjectId(payload.IdTransaction)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		transaction, err := services.GetPortfolioTransactionService(idTransaction, authSession.IDUser)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if transaction.ID.IsZero() {
			res.Error("FAIL", "La transaccion enviada no existe", "DVOPR064", payload.IdTransaction, cmm.NewEmptyErrorHandler())
			return
		}

		references, err := validatePortfolioTransactionReferences(authSession.IDUser, payload.IdTypeTransaction, payload.IdAsset, payload.IdOpportunity)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		r = cmm.SetInRequestContext(r, "transaction", &transaction)
		r = cmm.SetInRequestContext(r, "typeTransaction", &references.typeTransaction)
		r = cmm.SetInRequestContext(r, "asset", &references.asset)
		r = cmm.SetInRequestContext(r, "opportunity", &references.opportunity)
		next.ServeHTTP(w, r)
	})
}

// DeletePortfolioTransactionDataValidate valida que la transaccion sea del usuario. Deja la transaccion en el contexto
// (transaction)
func DeletePortfolioTransactionDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.DeletePortfolioTransactionFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR065", nil, err)
			return
		}

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR066", nil, err)
			return
		}

		idTransaction, err := cmm.ParseHexToObjectId(payload.IdTransaction)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		transaction, err := services.GetPortfolioTransactionService(idTransaction, authSession.IDUser)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if transaction.ID.IsZero() {
			res.Error("FAIL", "La transaccion enviada no existe", "DVOPR067", payload.IdTransaction, cmm.NewEmptyErrorHandler())
			return
		}

		r = cmm.SetInRequestContext(r, "transaction", &transaction)
		next.ServeHTTP(w, r)
	})
}

// ---------- Backtesting ----------

// BacktestDatasetUploadDataValidate valida el asset, la temporalidad y el CSV: columnas, velas coherentes y ordenadas,
// distancia entre velas de la temporalidad (huecos solo con allowSessionGaps) y columnas completas de cada trigger.
// Deja en el contexto el asset, la temporalidad y los datos del archivo (backtestFile, sin el SHA-256)
func BacktestDatasetUploadDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.BacktestDatasetUploadFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR068", nil, err)
			return
		}

		file, err := cmm.GetFromRequestContext[*cmm.UploadedFile](r, "file")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR069", nil, err)
			return
		}

		asset, err := validateAssetExists(payload.IdAsset)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		timeframe, err := findCatalog(payload.IdCandlestickTimeframe, cmm.CatalogTypeCandleStick)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if timeframe.ID.IsZero() {
			res.Error("FAIL", "La temporalidad enviada no existe", "DVOPR070", payload.IdCandlestickTimeframe, cmm.NewEmptyErrorHandler())
			return
		}
		if !cmm.IsKnownTimeframeTag(timeframe.Tag) {
			res.Error("FAIL", "La temporalidad no tiene una duracion conocida para el backtest", "DVOPR071", timeframe.Tag, cmm.NewEmptyErrorHandler())
			return
		}

		bars, err := backtest.ParseChartCSV(file.Content)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, cmm.NewEmptyErrorHandler())
			return
		}

		allowSessionGaps := payload.AllowSessionGaps == "true"
		gaps, err := backtest.ValidateChartTimeframe(bars, cmm.ParseTimeframeTag(timeframe.Tag), allowSessionGaps)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, cmm.NewEmptyErrorHandler())
			return
		}

		fileData := models.BacktestDatasetFileData{
			OriginalName:     file.Name,
			SizeBytes:        int64(len(file.Content)),
			RowCount:         len(bars),
			FirstBarAt:       bars[0].Time,
			LastBarAt:        bars[len(bars)-1].Time,
			AllowSessionGaps: allowSessionGaps,
			Gaps:             gaps,
		}

		r = cmm.SetInRequestContext(r, "asset", &asset)
		r = cmm.SetInRequestContext(r, "timeframe", &timeframe)
		r = cmm.SetInRequestContext(r, "backtestFile", &fileData)
		next.ServeHTTP(w, r)
	})
}

// CreateBacktestRunsDataValidate valida que el dataset exista y que cada trigger exista, sea del asset y la temporalidad
// del dataset, tenga pine_code (sus señales salen de ejecutarlo) y sea de compra o venta. Responde todos los problemas juntos. Deja en el
// contexto el dataset y los triggers en el orden enviado
func CreateBacktestRunsDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.CreateBacktestRunsFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR072", nil, err)
			return
		}

		idDataset, err := cmm.ParseHexToObjectId(payload.IdDataset)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		dataset, err := services.GetBacktestDatasetService(idDataset)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if dataset.ID.IsZero() {
			res.Error("FAIL", "El dataset enviado no existe", "DVOPR073", payload.IdDataset, cmm.NewEmptyErrorHandler())
			return
		}

		triggers := make([]models.TriggersModelType, 0, len(payload.IdTriggers))
		problems := []string{}
		for _, idTriggerHex := range payload.IdTriggers {
			idTrigger, err := cmm.ParseHexToObjectId(idTriggerHex)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}

			trigger, err := services.GetTriggerService(idTrigger)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}

			if trigger.ID.IsZero() {
				problems = append(problems, fmt.Sprintf("%s: el trigger no existe", idTriggerHex))
			} else {
				problems = append(problems, models.BacktestTriggerProblems(trigger, dataset)...)
			}
			triggers = append(triggers, trigger)
		}

		if len(problems) > 0 {
			res.Error("FAIL", "Algunos triggers no se pueden simular con el dataset", "DVOPR074", problems, cmm.NewEmptyErrorHandler())
			return
		}

		r = cmm.SetInRequestContext(r, "dataset", &dataset)
		r = cmm.SetInRequestContext(r, "triggers", triggers)
		next.ServeHTTP(w, r)
	})
}

// ---------- Agentes: instrucciones del super usuario y corridas a demanda ----------

// CreateAgentInstructionDataValidate valida que no se supere el tope de instrucciones pendientes: todas van completas en
// el snapshot de la empresa
func CreateAgentInstructionDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		pending, err := services.CountPendingAgentInstructionsService()
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if pending >= cmm.AgentInstructionsMaxPending {
			res.Error("FAIL", fmt.Sprintf("Ya hay %d instrucciones pendientes: borre una o espere la siguiente corrida de la empresa", pending), "DVOPR111", pending, cmm.NewEmptyErrorHandler())
			return
		}

		next.ServeHTTP(w, r)
	})
}

// DeleteAgentInstructionDataValidate valida que la instruccion exista y siga pendiente. Deja la instruccion en el
// contexto (instruction)
func DeleteAgentInstructionDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.DeleteAgentInstructionFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR112", nil, err)
			return
		}

		idInstruction, err := cmm.ParseHexToObjectId(payload.IdInstruction)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		instruction, err := services.GetAgentInstructionService(idInstruction)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if instruction.ID.IsZero() {
			res.Error("FAIL", "La instruccion enviada no existe", "DVOPR113", payload.IdInstruction, cmm.NewEmptyErrorHandler())
			return
		}
		if instruction.TagStatus != cmm.AgentInstructionStatusPending.Tag {
			res.Error("FAIL", "Solo se pueden borrar instrucciones pendientes", "DVOPR114", instruction.TagStatus, cmm.NewEmptyErrorHandler())
			return
		}

		r = cmm.SetInRequestContext(r, "instruction", &instruction)
		next.ServeHTTP(w, r)
	})
}

// CreateAgentRunRequestDataValidate valida la corrida a demanda: la instruccion solo va con la empresa, una sola
// pendiente o en ejecucion por flujo, el cupo de cmm.AgentRunRequestsPerDay y, con instruccion, el tope de
// instrucciones pendientes. Deja el flujo en el contexto (flow)
func CreateAgentRunRequestDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.CreateAgentRunRequestFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR115", nil, err)
			return
		}

		// El format validate solo acepta los tags del catalogo
		flow := cmm.AgentRequestFlows[payload.TagFlow]
		if payload.Instruction != "" && flow.Tag != cmm.AgentRequestFlowCompany.Tag {
			res.Error("FAIL", "La instruccion solo se envia con la corrida de la empresa de agentes", "DVOPR116", payload.TagFlow, cmm.NewEmptyErrorHandler())
			return
		}

		open, err := services.CountOpenAgentRunRequestsService(flow.Tag)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if open > 0 {
			res.Error("FAIL", "Ya hay una corrida de este flujo pendiente o en ejecucion", "DVOPR117", flow.Tag, cmm.NewEmptyErrorHandler())
			return
		}

		requested, err := services.CountAgentRunRequestsSinceService(time.Now().UTC().Add(-cmm.AgentRunRequestsWindow))
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		if requested >= cmm.AgentRunRequestsPerDay {
			res.Error("FAIL", fmt.Sprintf("Ya se pidieron %d corridas en las ultimas 24 horas", requested), "DVOPR118", requested, cmm.NewEmptyErrorHandler())
			return
		}

		if payload.Instruction != "" {
			pending, err := services.CountPendingAgentInstructionsService()
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}
			if pending >= cmm.AgentInstructionsMaxPending {
				res.Error("FAIL", fmt.Sprintf("Ya hay %d instrucciones pendientes: borre una o pida la corrida sin instruccion", pending), "DVOPR119", pending, cmm.NewEmptyErrorHandler())
				return
			}
		}

		r = cmm.SetInRequestContext(r, "flow", &flow)
		next.ServeHTTP(w, r)
	})
}

// DeleteAgentRunRequestDataValidate valida que la corrida a demanda exista y siga pendiente. La deja en el contexto
// (runRequest)
func DeleteAgentRunRequestDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.DeleteAgentRunRequestFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR120", nil, err)
			return
		}

		request, err := findAgentRunRequest(payload.IdRequest)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, payload.IdRequest, err)
			return
		}
		if request.TagStatus != cmm.AgentRequestStatusPending.Tag {
			res.Error("FAIL", "Solo se pueden cancelar corridas pendientes", "DVOPR121", request.TagStatus, cmm.NewEmptyErrorHandler())
			return
		}

		r = cmm.SetInRequestContext(r, "runRequest", &request)
		next.ServeHTTP(w, r)
	})
}

// FinishAgentRunRequestDataValidate valida que la corrida a demanda exista y siga en ejecucion. La deja en el contexto
// (runRequest)
func FinishAgentRunRequestDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.FinishAgentRunRequestFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVOPR122", nil, err)
			return
		}

		request, err := findAgentRunRequest(payload.IdRequest)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, payload.IdRequest, err)
			return
		}
		if request.TagStatus != cmm.AgentRequestStatusRunning.Tag {
			res.Error("FAIL", "La corrida a demanda no esta en ejecucion", "DVOPR123", request.TagStatus, cmm.NewEmptyErrorHandler())
			return
		}

		r = cmm.SetInRequestContext(r, "runRequest", &request)
		next.ServeHTTP(w, r)
	})
}

// findAgentRunRequest busca la corrida a demanda por su id en hexadecimal. Error si no existe
func findAgentRunRequest(idHex string) (models.AgentRunRequestsModelType, *cmm.ErrorHandler) {
	idRequest, err := cmm.ParseHexToObjectId(idHex)
	if !err.IsEmtpy() {
		return models.AgentRunRequestsModelType{}, err
	}

	request, err := services.GetAgentRunRequestService(idRequest)
	if !err.IsEmtpy() {
		return request, err
	}
	if request.ID.IsZero() {
		return request, cmm.NewErrorHandler(nil, "La corrida a demanda enviada no existe", cmm.LevelError, "DVOPR124")
	}

	return request, cmm.NewEmptyErrorHandler()
}
