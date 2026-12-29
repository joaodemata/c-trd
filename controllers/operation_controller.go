package controllers

import (
	fv "c_trd/format_validates"
	"c_trd/models"
	"c_trd/notifications"
	"c_trd/providers"
	"c_trd/services"
	"log"
	"net/http"
	"time"

	cmm "c_trd/common"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

func CreateOportunityController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("Solo peticiones POST entran aquí"))
	}
}

// CreateTriggerController registra un trigger nuevo con los datos ya validados en el data validate. Guarda el usuario
// de la sesion (copiado en la sesion) y la visibilidad validada
func CreateTriggerController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.CreateTriggerFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		asset, err := cmm.GetFromRequestContext[*models.AssetsModelType](r, "asset")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		action, err := cmm.GetFromRequestContext[*models.CatalogsModelType](r, "action")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		timeframe, err := cmm.GetFromRequestContext[*models.CatalogsModelType](r, "timeframe")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		conditions, err := cmm.GetFromRequestContext[[]models.ConditionsModelType](r, "conditions")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		visibility, err := cmm.GetFromRequestContext[*models.RecordVisibilityData](r, "visibility")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		trigger, err := models.NewTriggerModel(
			payload.Tag, payload.Name, payload.Description,
			asset.ID, asset.Tag, asset.Name,
			action.ID, action.Tag, action.Name,
			payload.MaxCandlestickQty, timeframe.ID, timeframe.Tag, timeframe.Name,
			authSession.RecordOwnerData, *visibility,
			&models.TriggerOptionalData{Conditions: conditions, PineCode: payload.Code},
		)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		idTrigger, err := services.CreateTriggerService(trigger)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		// El trigger de un agente espera al Financial Judge: su backtest se encola si ya existe el dataset de su asset y
		// temporalidad. Si falla el trigger ya esta creado; la corrida se encola al volver a subir el dataset
		var idBacktestRun *string
		if trigger.TagStatus == cmm.GenericStatusPendingFinancialAgent.Tag {
			idRun, err := services.QueueAgentTriggerBacktestService(trigger, authSession.RecordOwnerData)
			if !err.IsEmtpy() {
				log.Printf("[BACKTEST] No se pudo encolar el backtest del trigger %s: %s (%s)", trigger.Tag, err.Message, err.TrackingCode)
			}
			if idRun != "" {
				idBacktestRun = &idRun
			}
		}

		data := map[string]any{
			"idTrigger":     idTrigger,
			"idWebhook":     trigger.IDWebhook.Hex(),
			"idBacktestRun": idBacktestRun,
		}

		res.Send(http.StatusCreated, "SUCCESS", "Trigger creado exitosamente", "COPR003", data)
	}
}

// UpdateTriggerController reemplaza un trigger: el anterior queda borrado e inactivo y el nuevo apunta a el con
// id_reference y a la raiz de la cadena con id_reference_root. El id_webhook se conserva para no cambiar las alertas. Los datos ya fueron validados en el data validate
func UpdateTriggerController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.UpdateTriggerFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		previousTrigger, err := cmm.GetFromRequestContext[*models.TriggersModelType](r, "previousTrigger")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		asset, err := cmm.GetFromRequestContext[*models.AssetsModelType](r, "asset")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		action, err := cmm.GetFromRequestContext[*models.CatalogsModelType](r, "action")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		timeframe, err := cmm.GetFromRequestContext[*models.CatalogsModelType](r, "timeframe")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		conditions, err := cmm.GetFromRequestContext[[]models.ConditionsModelType](r, "conditions")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		idReference := previousTrigger.ID
		idReferenceRoot := models.TriggerReferenceRoot(*previousTrigger)
		idWebhook := models.TriggerWebhookID(*previousTrigger)

		// El usuario y la visibilidad no se envian en la peticion, se conservan los del trigger anterior.
		// El codigo se conserva solo si no se envia uno nuevo
		code := previousTrigger.PineCode
		if payload.Code != nil {
			code = payload.Code
		}
		// El super usuario es quien aprueba: si edita un trigger pendiente de un agente, queda activo
		active := cmm.GenericStatusActive
		trigger, err := models.NewTriggerModel(
			payload.Tag, payload.Name, payload.Description,
			asset.ID, asset.Tag, asset.Name,
			action.ID, action.Tag, action.Name,
			payload.MaxCandlestickQty, timeframe.ID, timeframe.Tag, timeframe.Name,
			previousTrigger.RecordOwnerData, previousTrigger.RecordVisibilityData,
			&models.TriggerOptionalData{
				Conditions:      conditions,
				IdWebhook:       &idWebhook,
				IdReference:     &idReference,
				IdReferenceRoot: &idReferenceRoot,
				PineCode:        code,
				Status:          &active,
			},
		)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		idTrigger, err := services.ReplaceTriggerService(previousTrigger.ID, trigger)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		data := map[string]any{
			"idTrigger":         idTrigger,
			"idPreviousTrigger": previousTrigger.ID.Hex(),
			"idReferenceRoot":   idReferenceRoot.Hex(),
			"idWebhook":         idWebhook.Hex(),
		}

		res.Send(http.StatusCreated, "SUCCESS", "Trigger actualizado exitosamente", "COPR005", data)
	}
}

// GoogleTrendsUploadController reemplaza el CSV de Google Trends del asset (ya validado en el data validate)
func GoogleTrendsUploadController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		file, err := cmm.GetFromRequestContext[*cmm.UploadedFile](r, "file")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		idAsset, err := cmm.GetFromRequestContext[primitive.ObjectID](r, "idAsset")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		series, err := cmm.GetFromRequestContext[*providers.GoogleTrendsFileSeries](r, "trendsSeries")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		if err := services.SaveGoogleTrendsFileService(idAsset, file.Content); !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		last := series.Points[len(series.Points)-1]
		data := map[string]any{
			"idAsset":       idAsset.Hex(),
			"keyword":       series.Keyword,
			"points":        len(series.Points),
			"periodSeconds": series.PeriodSeconds,
			"lastDate":      last.Date,
			"lastValue":     last.Value,
		}

		res.Send(http.StatusCreated, "SUCCESS", "CSV de Google Trends guardado", "COPR001", data)
	}
}

// GoogleTrendsSeriesController retorna la serie del CSV del asset. Solo la consumen las condiciones del cronjob
func GoogleTrendsSeriesController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		idAsset, err := cmm.GetFromRequestContext[primitive.ObjectID](r, "idAsset")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		series, err := services.GetGoogleTrendsFileService(idAsset)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Serie de Google Trends", "COPR002", series)
	}
}

// CreateConditionController registra una condicion nueva con la API, el proveedor y la peticion validados en el data validate.
// Guarda el usuario de la sesion y la visibilidad validada
func CreateConditionController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.CreateConditionFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		typeCondition, err := cmm.GetFromRequestContext[*models.CatalogsModelType](r, "typeCondition")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		visibility, err := cmm.GetFromRequestContext[*models.RecordVisibilityData](r, "visibility")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		conditionType := models.ConditionTypeData{ID: typeCondition.ID, Tag: typeCondition.Tag, Name: typeCondition.Name}

		// Condicion de webhook: su status solo cambia por POST /hook/condition con el idWebhook que se retorna
		if payload.IsWebhookOnly {
			condition, err := models.NewWebhookConditionModel(
				payload.Tag, payload.Name, payload.Description,
				conditionType,
				payload.IntervalSeconds,
				payload.Code,
				authSession.RecordOwnerData, *visibility,
			)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}

			idCondition, err := services.CreateConditionService(condition)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}

			data := map[string]any{
				"idCondition": idCondition,
				"idWebhook":   condition.IDWebhook.Hex(),
			}

			res.Send(http.StatusCreated, "SUCCESS", "Condicion de webhook creada exitosamente", "COPR020", data)
			return
		}

		parametersCallback, err := cmm.GetFromRequestContext[map[string]any](r, "parametersCallback")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		api, err := cmm.GetFromRequestContext[*models.ApisModelType](r, "api")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		provider, err := cmm.GetFromRequestContext[*models.ProvidersModelType](r, "provider")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		httpRequest, err := cmm.GetFromRequestContext[*providers.HTTPRequestConfig](r, "httpRequest")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		condition, err := models.NewConditionModel(
			payload.Tag, payload.Name, payload.Description,
			provider.ID, provider.Name,
			conditionType,
			api.ID,
			models.ConditionCronjobData{
				HttpRequest:        *httpRequest,
				CallbackFunction:   payload.CallbackFunction,
				ParametersCallback: parametersCallback,
				IntervalSeconds:    payload.IntervalSeconds,
			},
			authSession.RecordOwnerData, *visibility,
		)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		idCondition, err := services.CreateConditionService(condition)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		data := map[string]any{
			"idCondition": idCondition,
		}

		res.Send(http.StatusCreated, "SUCCESS", "Condicion creada exitosamente", "COPR004", data)
	}
}

// ---------- Agentes ----------

// CreateAgentThesisController agrega una tesis al final de la cola de los agentes
func CreateAgentThesisController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.CreateAgentThesisFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		asset, err := cmm.GetFromRequestContext[*models.AssetsModelType](r, "asset")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		action, err := cmm.GetFromRequestContext[*models.CatalogsModelType](r, "action")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		thesis, err := models.NewAgentThesisModel(
			payload.Thesis,
			payload.Rationale, payload.ProposedBy,
			asset.ID, asset.Tag, asset.Name,
			action.ID, action.Tag, action.Name,
			authSession.RecordOwnerData,
		)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		idThesis, err := services.CreateAgentThesisService(thesis)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusCreated, "SUCCESS", "Tesis agregada a la cola de los agentes", "COPR006", map[string]any{"idThesis": idThesis})
	}
}

// DeleteAgentThesisController saca de la cola una tesis pendiente (borrado logico)
func DeleteAgentThesisController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		thesis, err := cmm.GetFromRequestContext[*models.AgentThesesModelType](r, "thesis")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		err = services.DeleteAgentThesisService(thesis.ID, time.Now().UTC())
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Tesis borrada de la cola", "COPR007", map[string]any{"idThesis": thesis.ID.Hex()})
	}
}

// agentRunStart corrida creada y la tesis que debe procesar el runner
type agentRunStart struct {
	IDRun  string                      `json:"idRun"`
	Thesis models.AgentThesesModelType `json:"thesis"`
}

// StartAgentRunController toma las tesis mas antiguas de la cola (maximo cmm.AgentThesesPerRun) y crea una corrida por
// cada una a nombre del usuario agente. Sin tesis pendientes responde la lista vacia
func StartAgentRunController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		theses, err := services.ClaimAgentThesesService(time.Now().UTC())
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		runs := make([]agentRunStart, 0, len(theses))
		for _, thesis := range theses {
			run, err := models.NewAgentRunModel(thesis, authSession.RecordOwnerData)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}

			idRun, err := services.CreateAgentRunService(run)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}
			runs = append(runs, agentRunStart{IDRun: idRun, Thesis: thesis})
		}

		res.Send(http.StatusOK, "SUCCESS", "Corridas iniciadas", "COPR008", map[string]any{"runs": runs})
	}
}

// FinishAgentRunController cierra la corrida con sus pasos y deja la tesis procesada o de vuelta en la cola
func FinishAgentRunController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		finish, err := cmm.GetFromRequestContext[*services.AgentRunFinish](r, "runFinish")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		err = services.FinishAgentRunService(*finish, time.Now().UTC())
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Corrida cerrada", "COPR009", map[string]any{"idRun": finish.IDRun.Hex()})
	}
}

// ReviewConditionController aprueba o rechaza una condicion pendiente de aprobacion
func ReviewConditionController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.ReviewConditionFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		condition, err := cmm.GetFromRequestContext[*models.ConditionsModelType](r, "condition")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		now := time.Now().UTC()
		review, err := models.NewAgentRunReview(models.AgentRunReviewEntityCondition, condition.ID, payload.Decision, payload.Comment, now)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		approve := payload.Decision == fv.ReviewDecisionApprove
		err = services.ReviewConditionService(condition.ID, approve, review, now)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		data := map[string]any{"idCondition": condition.ID.Hex(), "decision": payload.Decision}
		res.Send(http.StatusOK, "SUCCESS", "Condicion revisada", "COPR010", data)
	}
}

// ReviewTriggerController aprueba o rechaza un trigger pendiente de aprobacion. Al aprobarlo tambien aprueba sus
// condiciones pendientes
func ReviewTriggerController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.ReviewTriggerFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		trigger, err := cmm.GetFromRequestContext[*models.TriggersModelType](r, "trigger")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		idConditions := make([]primitive.ObjectID, 0, len(trigger.Conditions))
		for _, condition := range trigger.Conditions {
			idConditions = append(idConditions, condition.IDCondition)
		}

		now := time.Now().UTC()
		review, err := models.NewAgentRunReview(models.AgentRunReviewEntityTrigger, trigger.ID, payload.Decision, payload.Comment, now)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		approve := payload.Decision == fv.ReviewDecisionApprove
		err = services.ReviewTriggerService(trigger.ID, approve, idConditions, review, now)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		data := map[string]any{"idTrigger": trigger.ID.Hex(), "decision": payload.Decision}
		res.Send(http.StatusOK, "SUCCESS", "Trigger revisado", "COPR011", data)
	}
}

// ---------- Propuestas de la empresa de agentes ----------

// CreateAgentProposalController registra una propuesta del usuario agente pendiente de revision del super usuario
func CreateAgentProposalController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.CreateAgentProposalFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		idCondition, err := cmm.GetFromRequestContext[*primitive.ObjectID](r, "proposalCondition")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		// El format validate ya limito tagType a los tipos del catalogo
		proposalType := cmm.AgentProposalTypes[payload.TagType]

		proposal, err := models.NewAgentProposalModel(
			proposalType,
			payload.ProposedBy, payload.Title, payload.Rationale,
			payload.Payload,
			payload.Evidence,
			idCondition,
			authSession.RecordOwnerData,
		)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		idProposal, err := services.CreateAgentProposalService(proposal)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusCreated, "SUCCESS", "Propuesta registrada, pendiente de revision", "COPR025", map[string]any{"idProposal": idProposal})
	}
}

// CreateAgentCompanyRunController registra la corrida semanal de la empresa de agentes y deja el memo del CEO como
// notificacion del super usuario
func CreateAgentCompanyRunController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.CreateAgentCompanyRunFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		idTheses := make([]primitive.ObjectID, 0, len(payload.Theses))
		for _, idHex := range payload.Theses {
			id, err := cmm.ParseHexToObjectId(idHex)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}
			idTheses = append(idTheses, id)
		}

		idProposals := make([]primitive.ObjectID, 0, len(payload.Proposals))
		for _, idHex := range payload.Proposals {
			id, err := cmm.ParseHexToObjectId(idHex)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}
			idProposals = append(idProposals, id)
		}

		idInstructions := make([]primitive.ObjectID, 0, len(payload.Instructions))
		for _, idHex := range payload.Instructions {
			id, err := cmm.ParseHexToObjectId(idHex)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}
			idInstructions = append(idInstructions, id)
		}

		ideas := make([]models.AgentCompanyIdea, 0, len(payload.Ideas))
		for _, idea := range payload.Ideas {
			ideas = append(ideas, models.AgentCompanyIdea{
				IdeaID: idea.IdeaId, Role: idea.Role, Kind: idea.Kind,
				Title: idea.Title, Rationale: idea.Rationale, Confidence: idea.Confidence,
			})
		}

		discarded := make([]models.AgentCompanyDiscard, 0, len(payload.Discarded))
		for _, discard := range payload.Discarded {
			discarded = append(discarded, models.AgentCompanyDiscard{IdeaID: discard.IdeaId, Reason: discard.Reason})
		}

		now := time.Now().UTC()
		steps := make([]models.AgentRunStep, 0, len(payload.Steps))
		for _, step := range payload.Steps {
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

		// El format validate solo acepta RUN-SUCCESS y RUN-FAILED
		status := cmm.AgentRunStatusFailed
		if payload.TagStatus == cmm.AgentRunStatusSuccess.Tag {
			status = cmm.AgentRunStatusSuccess
		}

		companyRun, err := models.NewAgentCompanyRunModel(status, models.AgentCompanyRunData{
			Memo: payload.Memo, Ideas: ideas, Discarded: discarded, IDTheses: idTheses, IDProposals: idProposals,
			Errors: payload.Errors, Steps: steps, StartedAt: payload.StartedAt,
		}, authSession.RecordOwnerData)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		idCompanyRun, err := services.CreateAgentCompanyRunService(companyRun)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		// Las instrucciones del super usuario quedan leidas solo si la corrida termino bien; si no, las lee la siguiente.
		// Si falla solo se registra en el log: la corrida ya quedo guardada
		if companyRun.TagStatus == cmm.AgentRunStatusSuccess.Tag {
			if err := services.ConsumeAgentInstructionsService(idInstructions, companyRun.ID, now); !err.IsEmtpy() {
				log.Printf("No se marcaron las instrucciones de la corrida %s: %v", companyRun.ID.Hex(), err)
			}
		}

		// Notificamos el memo en una go rutina. Si falla solo se registra en el log: el memo ya quedo en la corrida
		if companyRun.TagStatus == cmm.AgentRunStatusSuccess.Tag {
			go func(companyRun models.AgentCompanyRunsModelType) {
				superUser, err := services.GetSuperUserRecipientService()
				if !err.IsEmtpy() {
					log.Printf("No se notifico el memo de la corrida %s: %v", companyRun.ID.Hex(), err)
					return
				}
				if superUser.ID.IsZero() {
					log.Printf("No se notifico el memo de la corrida %s: no hay super usuario activo", companyRun.ID.Hex())
					return
				}

				notification, err := notifications.NewCompanyMemoNotification(companyRun, superUser)
				if !err.IsEmtpy() {
					log.Printf("No se notifico el memo de la corrida %s: %v", companyRun.ID.Hex(), err)
					return
				}

				if err := services.CreateNotificationService(notification); !err.IsEmtpy() {
					log.Printf("No se notifico el memo de la corrida %s: %v", companyRun.ID.Hex(), err)
				}
			}(companyRun)
		}

		res.Send(http.StatusCreated, "SUCCESS", "Corrida de la empresa de agentes registrada", "COPR027", map[string]any{"idCompanyRun": idCompanyRun})
	}
}

// ReviewAgentProposalController aprueba o rechaza una propuesta pendiente. Aprobarla no ejecuta lo que propone
func ReviewAgentProposalController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.ReviewAgentProposalFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		proposal, err := cmm.GetFromRequestContext[*models.AgentProposalsModelType](r, "proposal")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		approve := payload.Decision == fv.ReviewDecisionApprove
		err = services.ReviewAgentProposalService(proposal.ID, approve, payload.Comment, time.Now().UTC())
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		data := map[string]any{"idProposal": proposal.ID.Hex(), "decision": payload.Decision}
		res.Send(http.StatusOK, "SUCCESS", "Propuesta revisada", "COPR026", data)
	}
}

// ---------- Eliminar y revivir ----------

// DeleteConditionController elimina la condicion (STATUS-DEAD), elimina los triggers que la usan y cancela las
// oportunidades en curso de ambos. Las activas siguen su ciclo de vida
func DeleteConditionController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		condition, err := cmm.GetFromRequestContext[*models.ConditionsModelType](r, "condition")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		cascade, err := services.DeleteConditionService(condition.ID, time.Now().UTC())
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		data := map[string]any{
			"idCondition":           condition.ID.Hex(),
			"deadTriggers":          cascade.DeadTriggers,
			"canceledOpportunities": cascade.CanceledOpportunities,
		}
		res.Send(http.StatusOK, "SUCCESS", "Condicion eliminada", "COPR021", data)
	}
}

// ReviveConditionController revive la condicion: vuelve a inactiva. Sus triggers se reviven aparte
func ReviveConditionController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		condition, err := cmm.GetFromRequestContext[*models.ConditionsModelType](r, "condition")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		err = services.ReviveConditionService(*condition, time.Now().UTC())
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Condicion revivida", "COPR022", map[string]any{"idCondition": condition.ID.Hex()})
	}
}

// DeleteTriggerController elimina el trigger (STATUS-DEAD) y cancela las oportunidades en curso de todas sus versiones.
// Las activas siguen su ciclo de vida y se pueden seguir cancelando por el hook
func DeleteTriggerController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		trigger, err := cmm.GetFromRequestContext[*models.TriggersModelType](r, "trigger")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		cascade, err := services.DeleteTriggerService(*trigger, time.Now().UTC())
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		data := map[string]any{
			"idTrigger":             trigger.ID.Hex(),
			"canceledOpportunities": cascade.CanceledOpportunities,
		}
		res.Send(http.StatusOK, "SUCCESS", "Trigger eliminado", "COPR023", data)
	}
}

// ReviveTriggerController revive el trigger: vuelve a activo y el hook lo dispara de nuevo
func ReviveTriggerController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		trigger, err := cmm.GetFromRequestContext[*models.TriggersModelType](r, "trigger")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		err = services.ReviveTriggerService(trigger.ID, time.Now().UTC())
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Trigger revivido", "COPR024", map[string]any{"idTrigger": trigger.ID.Hex()})
	}
}

// ---------- Portfolio ----------

// CreatePortfolioController crea un portfolio vacio del usuario de la sesion
func CreatePortfolioController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.CreatePortfolioFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		portfolio, err := models.NewPortfolioModel(payload.Tag, payload.Name, payload.Description, authSession.RecordOwnerData)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		idPortfolio, err := services.CreatePortfolioService(portfolio)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusCreated, "SUCCESS", "Portfolio creado", "COPR012", map[string]any{"idPortfolio": idPortfolio})
	}
}

// UpdatePortfolioController cambia el tag, nombre y descripcion del portfolio. La cartera no cambia
func UpdatePortfolioController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.UpdatePortfolioFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		portfolio, err := cmm.GetFromRequestContext[*models.PortfolioModelType](r, "portfolio")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		err = services.UpdatePortfolioService(portfolio.ID, portfolio.IDUser, payload.Tag, payload.Name, payload.Description, time.Now().UTC())
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Portfolio actualizado", "COPR013", map[string]any{"idPortfolio": portfolio.ID.Hex()})
	}
}

// DeletePortfolioController borra logicamente el portfolio y sus transacciones
func DeletePortfolioController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		portfolio, err := cmm.GetFromRequestContext[*models.PortfolioModelType](r, "portfolio")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		err = services.DeletePortfolioService(portfolio.ID, portfolio.IDUser, time.Now().UTC())
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Portfolio borrado", "COPR014", map[string]any{"idPortfolio": portfolio.ID.Hex()})
	}
}

// CreatePortfolioTransactionController registra una transaccion en el portfolio y actualiza la posicion de su asset
func CreatePortfolioTransactionController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.CreatePortfolioTransactionFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		portfolio, err := cmm.GetFromRequestContext[*models.PortfolioModelType](r, "portfolio")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		typeTransaction, err := cmm.GetFromRequestContext[*models.CatalogsModelType](r, "typeTransaction")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		asset, err := cmm.GetFromRequestContext[*models.AssetsModelType](r, "asset")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		opportunity, err := cmm.GetFromRequestContext[*models.OpportunitiesModelType](r, "opportunity")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		// El asset y la oportunidad llegan con ID cero si no se enviaron
		opts := &models.PortfolioTransactionOptionalData{}
		if !asset.ID.IsZero() {
			opts.Asset = asset
		}
		if !opportunity.ID.IsZero() {
			idOpportunity := opportunity.ID
			opts.IDOpportunity = &idOpportunity
		}

		transaction, err := models.NewPortfolioTransactionModel(
			portfolio.ID,
			*typeTransaction,
			payload.Quantity, payload.UnitPrice, payload.Value, payload.Fee,
			payload.ExecutedAt,
			payload.Comment,
			authSession.RecordOwnerData,
			opts,
		)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		idTransaction, err := services.CreatePortfolioTransactionService(transaction)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusCreated, "SUCCESS", "Transaccion registrada", "COPR015", map[string]any{"idTransaction": idTransaction})
	}
}

// UpdatePortfolioTransactionController reemplaza los datos de la transaccion (mismo id, portfolio y fecha de creacion)
// y reconstruye la posicion de los assets afectados
func UpdatePortfolioTransactionController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.UpdatePortfolioTransactionFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		previous, err := cmm.GetFromRequestContext[*models.PortfolioTransactionsModelType](r, "transaction")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		typeTransaction, err := cmm.GetFromRequestContext[*models.CatalogsModelType](r, "typeTransaction")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		asset, err := cmm.GetFromRequestContext[*models.AssetsModelType](r, "asset")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		opportunity, err := cmm.GetFromRequestContext[*models.OpportunitiesModelType](r, "opportunity")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		// Se conservan el id y la fecha de creacion; el asset y la oportunidad llegan con ID cero si no se enviaron
		opts := &models.PortfolioTransactionOptionalData{ID: previous.ID, CreatedDate: previous.CreatedDate}
		if !asset.ID.IsZero() {
			opts.Asset = asset
		}
		if !opportunity.ID.IsZero() {
			idOpportunity := opportunity.ID
			opts.IDOpportunity = &idOpportunity
		}

		updated, err := models.NewPortfolioTransactionModel(
			previous.IDPortfolio,
			*typeTransaction,
			payload.Quantity, payload.UnitPrice, payload.Value, payload.Fee,
			payload.ExecutedAt,
			payload.Comment,
			previous.RecordOwnerData,
			opts,
		)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		err = services.ReplacePortfolioTransactionService(*previous, updated)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Transaccion actualizada", "COPR016", map[string]any{"idTransaction": updated.ID.Hex()})
	}
}

// DeletePortfolioTransactionController borra logicamente la transaccion y reconstruye la posicion de su asset
func DeletePortfolioTransactionController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		transaction, err := cmm.GetFromRequestContext[*models.PortfolioTransactionsModelType](r, "transaction")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		err = services.DeletePortfolioTransactionService(*transaction, time.Now().UTC())
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Transaccion borrada", "COPR017", map[string]any{"idTransaction": transaction.ID.Hex()})
	}
}

// ---------- Backtesting ----------

// BacktestDatasetUploadController guarda el CSV (ya validado) por su SHA-256 y crea o actualiza el dataset del asset y
// la temporalidad. El archivo anterior del dataset queda guardado para repetir corridas viejas
func BacktestDatasetUploadController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		file, err := cmm.GetFromRequestContext[*cmm.UploadedFile](r, "file")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		asset, err := cmm.GetFromRequestContext[*models.AssetsModelType](r, "asset")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		timeframe, err := cmm.GetFromRequestContext[*models.CatalogsModelType](r, "timeframe")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		fileData, err := cmm.GetFromRequestContext[*models.BacktestDatasetFileData](r, "backtestFile")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		fileSha256, err := services.SaveBacktestDatasetFileService(file.Content)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}
		fileData.FileSha256 = fileSha256

		dataset, err := models.NewBacktestDatasetModel(*asset, *timeframe, *fileData, authSession.RecordOwnerData)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		idDataset, err := services.UpsertBacktestDatasetService(dataset)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		idSavedDataset, err := cmm.ParseHexToObjectId(idDataset)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		// Los triggers de los agentes que esperan al Financial Judge con este asset y temporalidad y sin backtest. Si
		// falla el dataset ya esta guardado: se responde sin corridas y se puede volver a subir
		idRuns, err := services.QueuePendingAgentBacktestsService(idSavedDataset, authSession.RecordOwnerData)
		if !err.IsEmtpy() {
			log.Printf("[BACKTEST] No se pudieron encolar los backtests pendientes del dataset %s: %s (%s)", idDataset, err.Message, err.TrackingCode)
		}

		data := map[string]any{
			"idDataset":       idDataset,
			"fileSha256":      fileSha256,
			"rowCount":        dataset.RowCount,
			"firstBarAt":      dataset.FirstBarAt,
			"lastBarAt":       dataset.LastBarAt,
			"gaps":            dataset.Gaps,
			"queuedAgentRuns": idRuns,
		}

		res.Send(http.StatusCreated, "SUCCESS", "Dataset de backtest guardado", "COPR018", data)
	}
}

// CreateBacktestRunsController encola una corrida por trigger sobre el archivo actual del dataset. El binario
// cmd/backtester las ejecuta en orden de llegada
func CreateBacktestRunsController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.CreateBacktestRunsFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		dataset, err := cmm.GetFromRequestContext[*models.BacktestDatasetsModelType](r, "dataset")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		triggers, err := cmm.GetFromRequestContext[[]models.TriggersModelType](r, "triggers")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		settings := models.BacktestSettings{FeeBps: payload.FeeBps, SlippageBps: payload.SlippageBps, ConditionSource: payload.ConditionSource}
		runs := make([]models.BacktestRunsModelType, 0, len(triggers))
		for _, trigger := range triggers {
			pineCodeSha256 := services.PineCodeSha256Service(trigger.PineCode)
			run, err := models.NewBacktestRunModel(*dataset, trigger, pineCodeSha256, settings, authSession.RecordOwnerData)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}
			runs = append(runs, run)
		}

		idRuns, err := services.CreateBacktestRunsService(runs)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusCreated, "SUCCESS", "Corridas de backtest en cola", "COPR019", map[string]any{"idRuns": idRuns})
	}
}

// JudgeAgentTriggerController guarda el veredicto del Financial Judge (ya validado) sobre un trigger que espera al
// agente financiero
func JudgeAgentTriggerController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		judgement, err := cmm.GetFromRequestContext[*services.AgentTriggerJudgement](r, "judgement")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		err = services.JudgeAgentTriggerService(*judgement, time.Now().UTC())
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Veredicto del agente financiero guardado", "COPR028", map[string]any{"idTrigger": judgement.IDTrigger.Hex(), "decision": judgement.Decision})
	}
}

// ---------- Agentes: instrucciones del super usuario y corridas a demanda ----------

// CreateAgentInstructionController guarda una instruccion o idea del super usuario. No inicia ninguna corrida: la lee la
// siguiente corrida de la empresa de agentes
func CreateAgentInstructionController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.CreateAgentInstructionFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		instruction, err := models.NewAgentInstructionModel(payload.Instruction, authSession.RecordOwnerData)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		idInstruction, err := services.CreateAgentInstructionService(instruction)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusCreated, "SUCCESS", "Instruccion guardada para la siguiente corrida de la empresa", "COPR029", map[string]any{"idInstruction": idInstruction})
	}
}

// DeleteAgentInstructionController borra una instruccion que la empresa aun no leyo
func DeleteAgentInstructionController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		instruction, err := cmm.GetFromRequestContext[*models.AgentInstructionsModelType](r, "instruction")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		err = services.DeleteAgentInstructionService(instruction.ID, time.Now().UTC())
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Instruccion borrada", "COPR030", map[string]any{"idInstruction": instruction.ID.Hex()})
	}
}

// CreateAgentRunRequestController deja pendiente una corrida a demanda (y su instruccion, si se envio). La ejecuta el
// agent_runner del host en su siguiente consulta (-poll)
func CreateAgentRunRequestController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.CreateAgentRunRequestFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		authSession, err := cmm.GetFromRequestContext[*models.SessionsModelType](r, "authSession")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		flow, err := cmm.GetFromRequestContext[*cmm.CatalogStatus](r, "flow")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		var instruction *models.AgentInstructionsModelType
		var idInstruction *primitive.ObjectID
		if payload.Instruction != "" {
			newInstruction, err := models.NewAgentInstructionModel(payload.Instruction, authSession.RecordOwnerData)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}
			instruction = &newInstruction
			idInstruction = &newInstruction.ID
		}

		request, err := models.NewAgentRunRequestModel(*flow, idInstruction, authSession.RecordOwnerData)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		idRequest, err := services.CreateAgentRunRequestService(request, instruction)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		data := map[string]any{"idRequest": idRequest, "idInstruction": nil}
		if idInstruction != nil {
			data["idInstruction"] = idInstruction.Hex()
		}
		res.Send(http.StatusCreated, "SUCCESS", "Corrida pedida: el runner la ejecuta en los siguientes minutos", "COPR031", data)
	}
}

// DeleteAgentRunRequestController cancela una corrida a demanda que el runner aun no tomo
func DeleteAgentRunRequestController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		request, err := cmm.GetFromRequestContext[*models.AgentRunRequestsModelType](r, "runRequest")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		err = services.DeleteAgentRunRequestService(request.ID, time.Now().UTC())
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Corrida a demanda cancelada", "COPR032", map[string]any{"idRequest": request.ID.Hex()})
	}
}

// ClaimAgentRunRequestController toma la corrida a demanda pendiente mas antigua (usuario agente, agent_runner -poll).
// Sin pendientes responde request null
func ClaimAgentRunRequestController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		request, found, err := services.ClaimAgentRunRequestService(time.Now().UTC())
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		var claimed *models.AgentRunRequestsModelType
		if found {
			claimed = &request
		}
		res.Send(http.StatusOK, "SUCCESS", "Corrida a demanda consultada", "COPR033", map[string]any{"request": claimed})
	}
}

// FinishAgentRunRequestController cierra la corrida a demanda que ejecuto el runner
func FinishAgentRunRequestController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.FinishAgentRunRequestFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		request, err := cmm.GetFromRequestContext[*models.AgentRunRequestsModelType](r, "runRequest")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		// El format validate solo acepta REQUEST-DONE y REQUEST-FAILED
		status := cmm.AgentRequestStatusDone
		var message *string
		if payload.TagStatus == cmm.AgentRequestStatusFailed.Tag {
			status = cmm.AgentRequestStatusFailed
			message = &payload.Error
		}

		err = services.FinishAgentRunRequestService(request.ID, status, message, time.Now().UTC())
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		res.Send(http.StatusOK, "SUCCESS", "Corrida a demanda cerrada", "COPR034", map[string]any{"idRequest": request.ID.Hex()})
	}
}
