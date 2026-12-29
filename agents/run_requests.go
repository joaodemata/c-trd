package agents

import (
	"context"
	"fmt"
	"log"
	"strings"

	cmm "c_trd/common"
	"c_trd/models"
)

// RequestRunner ejecuta las corridas a demanda que pide el super usuario (agent_runner -poll, cron del host cada pocos
// minutos). Cada consulta toma como maximo una: la empresa de agentes o los agentes de las tesis con la fase del juez
type RequestRunner struct {
	Client  *CtrdClient
	Company *Company
	Runner  *Runner
}

// Poll toma la corrida a demanda pendiente mas antigua, ejecuta su flujo y la cierra como terminada o fallida. found es
// false si no habia ninguna: entonces no se llama a Claude. El error es el del flujo o, si el flujo termino bien, el de
// c-trd al cerrarla
func (p *RequestRunner) Poll(ctx context.Context) (bool, *cmm.ErrorHandler) {
	request, err := p.Client.ClaimRunRequest(ctx)
	if !err.IsEmtpy() {
		return false, err
	}
	if request == nil {
		return false, cmm.NewEmptyErrorHandler()
	}

	log.Printf("[AGENTS] Corrida a demanda %s: %s", request.ID.Hex(), request.TagFlow)
	errFlow := p.execute(ctx, *request)

	body := FinishRunRequestBody{IdRequest: request.ID.Hex(), TagStatus: cmm.AgentRequestStatusDone.Tag}
	if !errFlow.IsEmtpy() {
		body.TagStatus = cmm.AgentRequestStatusFailed.Tag
		body.Error = truncate(errFlow.Message, 4000)
	}

	finishCtx, cancel := finishContext(ctx)
	defer cancel()
	errFinish := p.Client.FinishRunRequest(finishCtx, body)
	if !errFinish.IsEmtpy() {
		log.Printf("[AGENTS] No se pudo cerrar la corrida a demanda %s: %s", request.ID.Hex(), errFinish.Message)
	}
	log.Printf("[AGENTS] Corrida a demanda %s: %s", request.ID.Hex(), body.TagStatus)

	if !errFlow.IsEmtpy() {
		return true, errFlow
	}
	return true, errFinish
}

// execute ejecuta el flujo de la corrida a demanda
func (p *RequestRunner) execute(ctx context.Context, request models.AgentRunRequestsModelType) *cmm.ErrorHandler {
	switch request.TagFlow {
	case cmm.AgentRequestFlowCompany.Tag:
		return p.runCompany(ctx)
	case cmm.AgentRequestFlowAgents.Tag:
		return p.runAgents(ctx)
	default:
		return cmm.NewErrorHandler(fmt.Errorf("flow %s", request.TagFlow), "Flujo de la corrida a demanda desconocido: "+request.TagFlow, cmm.LevelError, "AGREQE001")
	}
}

// runCompany corre la empresa de agentes. Falla si c-trd falla o si la corrida de la empresa quedo en RUN-FAILED
func (p *RequestRunner) runCompany(ctx context.Context) *cmm.ErrorHandler {
	result, err := p.Company.RunCompany(ctx)
	if !err.IsEmtpy() {
		return err
	}
	if result.Run.TagStatus != cmm.AgentRunStatusSuccess.Tag {
		return cmm.NewErrorHandler(fmt.Errorf("company run %s", result.Run.TagStatus), "La empresa de agentes fallo: "+strings.Join(result.Run.Errors, "; "), cmm.LevelError, "AGREQE002")
	}
	return cmm.NewEmptyErrorHandler()
}

// runAgents procesa la cola de tesis y, si no hubo un fallo fatal, la fase del Financial Judge (igual que el jueves)
func (p *RequestRunner) runAgents(ctx context.Context) *cmm.ErrorHandler {
	if err := p.Runner.Run(ctx); !err.IsEmtpy() {
		return err
	}
	return p.Runner.Judge(ctx)
}
