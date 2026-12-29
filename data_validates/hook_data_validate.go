package data_validates

import (
	cmm "c_trd/common"
	fv "c_trd/format_validates"
	"c_trd/services"
	"net/http"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TriggerHookDataValidate valida el trigger del webhook y deja en el contexto los datos para el controller
func TriggerHookDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Creamos el response
		res := cmm.NewResponseHandler(w)

		// Extraemos el payload
		// payload, ok := r.Context().Value("payload").(*fv.TriggerHookFormat)
		payload, err := cmm.GetFromRequestContext[*fv.TriggerHookFormat](r, "payload")

		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVHOOK001", nil, err)
			return
		}

		idWebhook, err := cmm.ParseHexToObjectId(payload.IdWebhook)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		// Buscamos la version vigente del trigger con ese id de webhook para validar si existe
		triggerData, err := services.GetTriggerByWebhookService(idWebhook)

		// Validamos que no este vacio
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		if triggerData.ID.IsZero() {
			res.Error("FAIL", "El trigger enviado no existe", "DVHOOK002", payload.IdWebhook, cmm.NewEmptyErrorHandler())
			return
		}

		// Un trigger creado por un agente no dispara oportunidades hasta que el super usuario lo apruebe
		if triggerData.TagStatus == cmm.GenericStatusPendingFinancialAgent.Tag {
			res.Error("FAIL", "El trigger esta pendiente del agente financiero", "DVHOOK014", payload.IdWebhook, cmm.NewEmptyErrorHandler())
			return
		}
		if triggerData.TagStatus == cmm.GenericStatusPendingForApprove.Tag {
			res.Error("FAIL", "El trigger esta pendiente de aprobacion", "DVHOOK005", payload.IdWebhook, cmm.NewEmptyErrorHandler())
			return
		}
		if triggerData.TagStatus == cmm.GenericStatusNotApproved.Tag {
			res.Error("FAIL", "El trigger no fue aprobado", "DVHOOK006", payload.IdWebhook, cmm.NewEmptyErrorHandler())
			return
		}

		// Cancelacion: no importan las condiciones, solo la razon y la oportunidad en curso o activa del trigger
		if payload.IdCancel != "" {
			idCancel, err := cmm.ParseHexToObjectId(payload.IdCancel)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}

			cancelReason, err := services.GetCatalogService(idCancel, cmm.CatalogTypeCancelReason)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}

			if cancelReason.ID.IsZero() {
				res.Error("FAIL", "La razon de cancelacion enviada no existe", "DVHOOK003", payload.IdCancel, cmm.NewEmptyErrorHandler())
				return
			}

			opportunity, err := services.GetActiveOpportunity(triggerData.ID)
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}

			if opportunity.ID.IsZero() {
				res.Error("FAIL", "El trigger no tiene una oportunidad en curso o activa para cancelar", "DVHOOK004", payload.IdWebhook, cmm.NewEmptyErrorHandler())
				return
			}

			r = cmm.SetInRequestContext(r, "cancelReason", &cancelReason)
			r = cmm.SetInRequestContext(r, "opportunity", &opportunity)

			next.ServeHTTP(w, r)
			return
		}

		// Un trigger eliminado (o inactivo) no abre oportunidades. Va despues de la cancelacion para que la oportunidad
		// activa que dejo pueda seguir cancelandose desde TradingView
		if triggerData.TagStatus != cmm.GenericStatusActive.Tag {
			res.Error("FAIL", "Este trigger actualmente no esta activo, si desea volver a usarlo reactivelo.", "DVHOOK012", payload.IdWebhook, cmm.NewEmptyErrorHandler())
			return
		}

		// Buscamos el status actual de las condiciones del trigger para copiarlas a la oportunidad
		idConditions := make([]primitive.ObjectID, 0, len(triggerData.Conditions))
		for _, condition := range triggerData.Conditions {
			idConditions = append(idConditions, condition.IDCondition)
		}

		conditions, err := services.GetConditionsByIDsService(idConditions)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		// Inyectar en el contexto
		r = cmm.SetInRequestContext(r, "triggerData", &triggerData)
		r = cmm.SetInRequestContext(r, "conditions", conditions)

		// Seguimos al controlador
		next.ServeHTTP(w, r)
	})
}

// ConditionHookDataValidate valida que la condicion del hook exista, sea is_webhook_only y este aprobada, y la deja
// en el contexto para el controller
func ConditionHookDataValidate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Creamos el response
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.ConditionHookFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, "DVHOOK007", nil, err)
			return
		}

		idWebhook, err := cmm.ParseHexToObjectId(payload.IdWebhook)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		condition, err := services.GetWebhookConditionService(idWebhook)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		if condition.ID.IsZero() {
			res.Error("FAIL", "La condicion enviada no existe", "DVHOOK008", payload.IdWebhook, cmm.NewEmptyErrorHandler())
			return
		}

		// Las condiciones del cronjob solo cambian de status con su callback
		if !condition.IsWebhookOnly {
			res.Error("FAIL", "La condicion no se actualiza por webhook", "DVHOOK009", payload.IdWebhook, cmm.NewEmptyErrorHandler())
			return
		}

		// Una condicion creada por un agente no cambia de status hasta que el super usuario la apruebe
		if condition.TagStatus == cmm.GenericStatusPendingForApprove.Tag {
			res.Error("FAIL", "La condicion esta pendiente de aprobacion", "DVHOOK010", payload.IdWebhook, cmm.NewEmptyErrorHandler())
			return
		}
		if condition.TagStatus == cmm.GenericStatusNotApproved.Tag {
			res.Error("FAIL", "La condicion no fue aprobada", "DVHOOK011", payload.IdWebhook, cmm.NewEmptyErrorHandler())
			return
		}
		if condition.TagStatus == cmm.GenericStatusDead.Tag {
			res.Error("FAIL", "La condicion actualmente no esta activa, si desea volver a usarla reactivela.", "DVHOOK013", payload.IdWebhook, cmm.NewEmptyErrorHandler())
			return
		}

		r = cmm.SetInRequestContext(r, "condition", &condition)

		next.ServeHTTP(w, r)
	})
}
