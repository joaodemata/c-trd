package cronjobs

import (
	"context"
	"log"
	"time"

	cmm "c_trd/common"
	"c_trd/notifications"
	"c_trd/services"
)

// ProcessPendingNotifications envia por su canal las notificaciones pendientes o fallidas con intentos disponibles,
// las mas antiguas primero, y guarda el resultado de cada envio. Sin token de telegram no envia nada, asi no se gastan
// intentos. Retorna cuantas se enviaron
func ProcessPendingNotifications() int {
	if !notifications.IsTelegramConfigured() {
		log.Printf("No esta configurado %s, no se envian notificaciones", cmm.TelegramBotTokenEnv)
		return 0
	}

	pending, err := services.GetSendableNotificationsService(cmm.NotificationSendBatchSize)
	if !err.IsEmtpy() {
		log.Printf("Error obteniendo las notificaciones por enviar: %v", err)
		return 0
	}

	sent := 0
	for _, notification := range pending {
		ctx, cancel := context.WithTimeout(context.Background(), cmm.NotificationSendTimeout)
		providerMessageID, errSend := notifications.SendNotification(ctx, notification)
		cancel()

		if !errSend.IsEmtpy() {
			if err := services.MarkNotificationFailedService(notification.ID, errSend.TrackingCode, errSend.Error(), time.Now().UTC()); !err.IsEmtpy() {
				log.Printf("Error guardando el fallo de la notificacion %s: %v", notification.ID.Hex(), err)
			}
			continue
		}

		if err := services.MarkNotificationSentService(notification.ID, providerMessageID, time.Now().UTC()); !err.IsEmtpy() {
			log.Printf("Error guardando el envio de la notificacion %s: %v", notification.ID.Hex(), err)
			continue
		}

		sent++
	}

	if len(pending) > 0 {
		log.Printf("Notificaciones por enviar: %d, enviadas: %d", len(pending), sent)
	}

	return sent
}
