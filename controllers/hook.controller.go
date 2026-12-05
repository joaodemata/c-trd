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

// TriggerHookController crea o cancela la oportunidad del trigger que disparo el sistema externo
func TriggerHookController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Creamos el response
		res := cmm.NewResponseHandler(w)

		triggerData, err := cmm.GetFromRequestContext[*models.TriggersModelType](r, "triggerData")

		// Verificamos si hay error de parseo
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		payload, err := cmm.GetFromRequestContext[*fv.TriggerHookFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		// Cancelacion: la oportunidad pasa a CANCELED de inmediato con el precio de TradingView
		if payload.IdCancel != "" {
			cancelReason, err := cmm.GetFromRequestContext[*models.CatalogsModelType](r, "cancelReason")
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}

			opportunity, err := cmm.GetFromRequestContext[*models.OpportunitiesModelType](r, "opportunity")
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}

			err = services.CancelOpportunityService(opportunity.ID, *cancelReason, payload.Price, time.Now().UTC())
			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}

			// Avisamos a los clientes del websocket que recarguen el listado de oportunidades
			cmm.PublishEvent(cmm.Event{TypeEvent: cmm.EventOpportunitiesUpdated})

			data := map[string]any{
				"idOpportunity": opportunity.ID.Hex(),
			}

			res.Send(http.StatusAccepted, "SUCCESS", "Oportunidad cancelada exitosamente", "CHOOK002", data)
			return
		}

		conditions, err := cmm.GetFromRequestContext[[]models.ConditionsModelType](r, "conditions")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		// Id de la oportunidad creada
		var idOpportunity string

		// Validamos si ya existe oportunidad activa del trigger
		existOpportunity, err := services.GetActiveOpportunity(triggerData.ID)

		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		// Si no existe lo creamos
		if existOpportunity.ID.IsZero() {

			opportunity, err := models.NewOpportunityModel(triggerData.ID,
				triggerData.Tag,
				triggerData.Name,
				triggerData.Description,
				triggerData.IDAsset,
				triggerData.TagAsset,
				triggerData.Asset,
				triggerData.IDAction,
				triggerData.TagAction,
				triggerData.Action,
				triggerData.MaxCandlestickQty,
				triggerData.IDCandlestickTimeframe,
				triggerData.TagCandlestickTimeframe,
				triggerData.CandlestickTimeframe,
				// La oportunidad es del usuario del trigger y la ven los mismos que ven el trigger
				triggerData.RecordOwnerData,
				triggerData.RecordVisibilityData,
				&models.OpportunityOptionalData{
					StopLoss:       newRiskManagement(payload.StopLoss),
					TakeProfit:     newRiskManagement(payload.TakeProfit),
					Conditions:     conditions,
					Metadata:       payload.Metadata,
					PriceTriggered: &payload.Price,
					// Sin condiciones nace activa con el mismo precio de TradingView, el modelo lo ignora si nace en curso
					PriceActiveOpportunity: &payload.Price,
				})

			// Validamos que no haya errores

			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}

			// Oportunidad creada
			createdOpportunity, err := services.CreateOpportunityService(opportunity)

			idOpportunity = createdOpportunity

			if !err.IsEmtpy() {
				res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
				return
			}

			// Avisamos a los clientes del websocket que recarguen el listado de oportunidades
			cmm.PublishEvent(cmm.Event{TypeEvent: cmm.EventOpportunitiesUpdated})

			// Notificamos al dueño la oportunidad creada (o activa si nacio sin condiciones) en una go rutina, asi el
			// hook no espera a la base de datos. Si falla solo se registra en el log: la oportunidad ya existe
			go func(opportunity models.OpportunitiesModelType) {
				recipients, err := services.GetNotificationRecipientsService([]primitive.ObjectID{opportunity.IDUser})
				if !err.IsEmtpy() {
					log.Printf("No se notifico la oportunidad %s: %v", opportunity.ID.Hex(), err)
					return
				}

				owner, isRecipient := recipients[opportunity.IDUser]
				if !isRecipient {
					log.Printf("No se notifico la oportunidad %s: el dueño no existe o esta inactivo", opportunity.ID.Hex())
					return
				}

				notification, err := notifications.NewOpportunityNotification(opportunity, owner)
				if !err.IsEmtpy() {
					log.Printf("No se notifico la oportunidad %s: %v", opportunity.ID.Hex(), err)
					return
				}

				if err := services.CreateNotificationService(notification); !err.IsEmtpy() {
					log.Printf("No se notifico la oportunidad %s: %v", opportunity.ID.Hex(), err)
				}
			}(opportunity)
		} else {
			idOpportunity = existOpportunity.ID.Hex()
		}

		// Response Data
		data := map[string]any{
			"idOpportunity": idOpportunity,
		}

		res.Send(http.StatusAccepted, "SUCCESS", "Oportunidad creada exitosamente", "CHOOK001", data)
	}
}

// newRiskManagement convierte los objetivos del hook al modelo de la oportunidad. Retorna nil si no vienen,
// asi el modelo los guarda como []
func newRiskManagement(targets []fv.RiskManagementFormat) []models.RiskManagement {
	if len(targets) == 0 {
		return nil
	}

	result := make([]models.RiskManagement, 0, len(targets))
	for _, target := range targets {
		result = append(result, models.RiskManagement{TargetPrice: target.Price, Probability: target.Probability})
	}

	return result
}

// ConditionHookController guarda el status que envio el sistema externo para una condicion is_webhook_only, lo replica en
// las oportunidades en curso y guarda la evaluacion. Cada llamada renueva el vencimiento del status (heartbeat); si el
// hook deja de llamar, el cronjob pasa la condicion a inactiva. El cronjob activa las oportunidades en su siguiente ciclo
func ConditionHookController() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Creamos el response
		res := cmm.NewResponseHandler(w)

		payload, err := cmm.GetFromRequestContext[*fv.ConditionHookFormat](r, "payload")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		condition, err := cmm.GetFromRequestContext[*models.ConditionsModelType](r, "condition")
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		newStatus, err := services.NewWebhookConditionStatusService(*condition, payload.TagStatus)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		// La evaluacion guarda 1 si la condicion quedo activa y 0 si quedo inactiva, el webhook no envia un valor medido
		executedAt := time.Now().UTC()
		accepted := payload.TagStatus == cmm.GenericStatusActive.Tag
		value := 0.0
		if accepted {
			value = 1
		}

		evaluationData := models.ConditionEvaluationData{
			Evaluated:  true,
			Result:     providers.CallbackResult{Accepted: accepted, Value: value},
			ExecutedAt: executedAt,
		}

		evaluation, err := models.NewConditionEvaluationModel(*condition, evaluationData)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		update := services.WebhookConditionUpdate{
			IDCondition: condition.ID,
			NewStatus:   newStatus,
			Metadata:    payload.Metadata,
			Evaluation:  evaluation,
			ExecutedAt:  executedAt,
			ExpiresAt:   services.WebhookConditionExpiresAtService(*condition, executedAt),
		}

		err = services.SaveWebhookConditionService(update)
		if !err.IsEmtpy() {
			res.Error("FAIL", err.Message, err.TrackingCode, nil, err)
			return
		}

		// Avisamos a los clientes del websocket solo si cambio el status
		statusChanged := newStatus != nil
		if statusChanged {
			cmm.PublishEvent(cmm.Event{TypeEvent: cmm.EventOpportunitiesUpdated})
		}

		data := map[string]any{
			"idCondition":   condition.ID.Hex(),
			"tagStatus":     payload.TagStatus,
			"statusChanged": statusChanged,
		}

		res.Send(http.StatusAccepted, "SUCCESS", "Condicion actualizada exitosamente", "CHOOK003", data)
	}
}
