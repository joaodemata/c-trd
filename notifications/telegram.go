package notifications

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	cmm "c_trd/common"
)

// telegramClient cliente HTTP del bot; el tiempo maximo de cada envio lo da el ctx
var telegramClient = &http.Client{}

// telegramSendMessageRequest cuerpo de sendMessage (texto plano, sin parse_mode, asi no hay que escapar nada)
type telegramSendMessageRequest struct {
	ChatID                int64  `json:"chat_id"`
	Text                  string `json:"text"`
	DisableWebPagePreview bool   `json:"disable_web_page_preview"`
}

// telegramResponse respuesta de la API de bots de telegram
type telegramResponse struct {
	Ok          bool   `json:"ok"`
	ErrorCode   int    `json:"error_code"`
	Description string `json:"description"`
	Result      struct {
		MessageID int64 `json:"message_id"`
	} `json:"result"`
}

// telegramToken token del bot, vacio si no esta configurado
func telegramToken() string {
	return strings.TrimSpace(os.Getenv(cmm.TelegramBotTokenEnv))
}

// telegramAPIURL URL base de la API de telegram
func telegramAPIURL() string {
	apiURL := strings.TrimSpace(os.Getenv(cmm.TelegramAPIURLEnv))
	if apiURL == "" {
		return cmm.TelegramDefaultAPIURL
	}

	return strings.TrimRight(apiURL, "/")
}

// sendTelegramMessage envia el texto al chat y retorna el message_id. Los errores nunca incluyen la URL, porque
// lleva el token del bot
func sendTelegramMessage(ctx context.Context, chatID string, text string) (string, *cmm.ErrorHandler) {
	token := telegramToken()
	if token == "" {
		return "", cmm.NewErrorHandler(fmt.Errorf("%s vacio", cmm.TelegramBotTokenEnv), "No esta configurado el token del bot de telegram", cmm.LevelError, "NTELE001")
	}

	parsedChatID, errParse := strconv.ParseInt(strings.TrimSpace(chatID), 10, 64)
	if errParse != nil {
		return "", cmm.NewErrorHandler(errParse, "El chat_id de telegram no es numerico", cmm.LevelError, "NTELE002")
	}

	body, errJSON := json.Marshal(telegramSendMessageRequest{ChatID: parsedChatID, Text: text, DisableWebPagePreview: true})
	if errJSON != nil {
		return "", cmm.NewErrorHandler(errJSON, "Error armando el mensaje de telegram", cmm.LevelError, "NTELE003")
	}

	request, errRequest := http.NewRequestWithContext(ctx, http.MethodPost, telegramAPIURL()+"/bot"+token+"/sendMessage", bytes.NewReader(body))
	if errRequest != nil {
		return "", cmm.NewErrorHandler(withoutURL(errRequest), "Error creando la peticion a telegram", cmm.LevelError, "NTELE004")
	}
	request.Header.Set("Content-Type", "application/json")

	response, errDo := telegramClient.Do(request)
	if errDo != nil {
		return "", cmm.NewErrorHandler(withoutURL(errDo), "Error enviando el mensaje a telegram", cmm.LevelError, "NTELE005")
	}
	defer response.Body.Close()

	responseBody, errRead := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if errRead != nil {
		return "", cmm.NewErrorHandler(errRead, "Error leyendo la respuesta de telegram", cmm.LevelError, "NTELE006")
	}

	var result telegramResponse
	if errDecode := json.Unmarshal(responseBody, &result); errDecode != nil {
		return "", cmm.NewErrorHandler(fmt.Errorf("http %d: %w", response.StatusCode, errDecode), "Respuesta invalida de telegram", cmm.LevelError, "NTELE007")
	}

	if !result.Ok {
		return "", cmm.NewErrorHandler(fmt.Errorf("telegram %d: %s", result.ErrorCode, result.Description), "Telegram rechazo el mensaje", cmm.LevelError, "NTELE008")
	}

	return strconv.FormatInt(result.Result.MessageID, 10), cmm.NewEmptyErrorHandler()
}

// withoutURL quita la URL (con el token) de los errores de net/http y deja solo la causa
func withoutURL(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return fmt.Errorf("%s: %w", urlErr.Op, urlErr.Err)
	}

	return err
}
