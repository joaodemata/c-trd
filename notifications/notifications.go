// Package notifications arma los mensajes y los envia por cada canal (un archivo por canal: telegram.go, ...).
// Los demas paquetes solo usan las funciones de este archivo. No accede a la base de datos: crear, listar y
// actualizar las notificaciones lo hace services/notifications_service.go
package notifications

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	cmm "c_trd/common"
	"c_trd/models"
)

// NewOpportunityNotification arma la notificacion del status actual de la oportunidad para su dueño:
//   - OPPORTUNITY-ONGOING: oportunidad creada, con el status de sus condiciones si falta alguna por cumplirse
//   - OPPORTUNITY-ACTIVE: oportunidad activa (paso a activa o nacio activa por no tener condiciones)
//
// Si el dueño tiene chat_id de telegram es de tipo OPPORTUNITY (pendiente de envio), si no es de tipo FRONTEND.
// La llave de deduplicacion es <idOpportunity>:<tagStatus>, asi cada evento se notifica una sola vez
func NewOpportunityNotification(opportunity models.OpportunitiesModelType, owner models.UsersModelType) (models.NotificationsModelType, *cmm.ErrorHandler) {
	var message string
	switch opportunity.TagStatus {
	case cmm.OpportunityStatusOngoing.Tag:
		message = opportunityCreatedMessage(opportunity)
	case cmm.OpportunityStatusActive.Tag:
		message = opportunityActiveMessage(opportunity)
	default:
		return models.NotificationsModelType{}, cmm.NewErrorHandler(fmt.Errorf("status %s", opportunity.TagStatus), "La oportunidad no tiene un status que se notifique", cmm.LevelError, "NNOTE001")
	}

	typeNotification := cmm.NotificationTypeFrontend
	destination := ""
	if owner.Config.TelegramChatID != nil {
		typeNotification = cmm.NotificationTypeOpportunity
		destination = strconv.FormatInt(*owner.Config.TelegramChatID, 10)
	}

	notification, err := models.NewNotificationModel(typeNotification, models.NotificationData{
		IDUser:      owner.ID,
		Destination: destination,
		Message:     message,
		DedupKey:    opportunity.ID.Hex() + ":" + opportunity.TagStatus,
	})
	if !err.IsEmtpy() {
		return notification, err
	}

	return notification, cmm.NewEmptyErrorHandler()
}

// NewCompanyMemoNotification arma la notificacion del memo semanal del CEO de la empresa de agentes para el super
// usuario. Si tiene chat_id de telegram es de tipo AGENT_RUN (pendiente de envio), si no es de tipo FRONTEND. La llave de
// deduplicacion es <idCompanyRun>:COMPANY_MEMO
func NewCompanyMemoNotification(companyRun models.AgentCompanyRunsModelType, superUser models.UsersModelType) (models.NotificationsModelType, *cmm.ErrorHandler) {
	typeNotification := cmm.NotificationTypeFrontend
	destination := ""
	if superUser.Config.TelegramChatID != nil {
		typeNotification = cmm.NotificationTypeAgentRun
		destination = strconv.FormatInt(*superUser.Config.TelegramChatID, 10)
	}

	notification, err := models.NewNotificationModel(typeNotification, models.NotificationData{
		IDUser:      superUser.ID,
		Destination: destination,
		Message:     companyMemoMessage(companyRun),
		DedupKey:    companyRun.ID.Hex() + ":COMPANY_MEMO",
	})
	if !err.IsEmtpy() {
		return notification, err
	}

	return notification, cmm.NewEmptyErrorHandler()
}

// companyMemoMessage memo del CEO con lo que se creo de verdad: el memo se escribe antes de crear las tesis y las
// propuestas, y c-trd puede rechazar alguna
func companyMemoMessage(companyRun models.AgentCompanyRunsModelType) string {
	var b strings.Builder

	fmt.Fprintf(&b, "🏢 Memo de la empresa de agentes\n")
	fmt.Fprintf(&b, "Tesis en cola: %d · Propuestas por revisar: %d\n", len(companyRun.IDTheses), len(companyRun.IDProposals))
	if len(companyRun.Errors) > 0 {
		fmt.Fprintf(&b, "⚠️ Problemas en la corrida: %d (detalle en la corrida)\n", len(companyRun.Errors))
	}
	fmt.Fprintf(&b, "\n%s", companyRun.Memo)

	return truncateMessage(b.String())
}

// IsTelegramConfigured indica si hay token del bot de telegram. Sin token el cronjob no intenta enviar, asi las
// notificaciones no gastan intentos
func IsTelegramConfigured() bool {
	return telegramToken() != ""
}

// SendNotification envia la notificacion por su canal y retorna el id del mensaje en el proveedor. Las de tipo
// FRONTEND no se envian (nacen enviadas); el resto va por telegram, el unico canal externo por ahora
func SendNotification(ctx context.Context, notification models.NotificationsModelType) (string, *cmm.ErrorHandler) {
	if notification.IDTypeNotification == cmm.NotificationTypeFrontend.ID {
		return "", cmm.NewErrorHandler(fmt.Errorf("notification %s", notification.ID.Hex()), "Las notificaciones del frontend no se envian", cmm.LevelError, "NNOTE002")
	}

	messageID, err := sendTelegramMessage(ctx, notification.Destination, notification.Message)
	if !err.IsEmtpy() {
		return "", err
	}

	return messageID, cmm.NewEmptyErrorHandler()
}

// opportunityCreatedMessage mensaje de la oportunidad creada. Las condiciones solo se muestran si falta alguna
func opportunityCreatedMessage(opportunity models.OpportunitiesModelType) string {
	var b strings.Builder

	fmt.Fprintf(&b, "🆕 Nueva oportunidad: %s · %s\n", opportunity.Asset, opportunity.Action)
	writeOpportunityDetail(&b, opportunity)

	met := 0
	for _, condition := range opportunity.Conditions {
		if condition.TagStatus == cmm.GenericStatusActive.Tag {
			met++
		}
	}

	if met < len(opportunity.Conditions) {
		fmt.Fprintf(&b, "\nCondiciones (%d/%d cumplidas):\n", met, len(opportunity.Conditions))
		for _, condition := range opportunity.Conditions {
			if condition.TagStatus == cmm.GenericStatusActive.Tag {
				fmt.Fprintf(&b, "✅ %s\n", condition.NameCondition)
				continue
			}
			fmt.Fprintf(&b, "❌ %s (%s)\n", condition.NameCondition, condition.Status)
		}
	}

	return truncateMessage(b.String())
}

// opportunityActiveMessage mensaje de la oportunidad activa
func opportunityActiveMessage(opportunity models.OpportunitiesModelType) string {
	var b strings.Builder

	fmt.Fprintf(&b, "🚀 Oportunidad activa: %s · %s\n", opportunity.Asset, opportunity.Action)
	writeOpportunityDetail(&b, opportunity)

	if opportunity.PriceActiveOportunity != nil {
		fmt.Fprintf(&b, "Precio de activacion: %s\n", formatPrice(*opportunity.PriceActiveOportunity))
	}

	return truncateMessage(b.String())
}

// writeOpportunityDetail datos comunes de los mensajes de oportunidades: trigger, precio, temporalidad, expiracion
// y gestion de riesgo
func writeOpportunityDetail(b *strings.Builder, opportunity models.OpportunitiesModelType) {
	fmt.Fprintf(b, "Trigger: %s\n", opportunity.Trigger)
	if opportunity.PriceTriggered != nil {
		fmt.Fprintf(b, "Precio de disparo: %s\n", formatPrice(*opportunity.PriceTriggered))
	}
	fmt.Fprintf(b, "Temporalidad: %s · Expira: %s UTC\n", opportunity.CandlestickTimeframe, opportunity.ExpirationDate.UTC().Format("2006-01-02 15:04"))
	if len(opportunity.StopLoss) > 0 {
		fmt.Fprintf(b, "Stop loss: %s\n", formatTargets(opportunity.StopLoss))
	}
	if len(opportunity.TakeProfit) > 0 {
		fmt.Fprintf(b, "Take profit: %s\n", formatTargets(opportunity.TakeProfit))
	}
}

// formatTargets precios objetivo separados por coma
func formatTargets(targets []models.RiskManagement) string {
	prices := make([]string, len(targets))
	for i, target := range targets {
		prices[i] = formatPrice(target.TargetPrice)
	}

	return strings.Join(prices, ", ")
}

// formatPrice precio sin ceros de sobra (los cripto pueden tener muchos decimales)
func formatPrice(price float64) string {
	return strconv.FormatFloat(price, 'f', -1, 64)
}

// truncateMessage corta el mensaje al largo maximo de telegram
func truncateMessage(message string) string {
	runes := []rune(message)
	if len(runes) <= cmm.TelegramMaxMessageLength {
		return message
	}

	return string(runes[:cmm.TelegramMaxMessageLength-1]) + "…"
}
