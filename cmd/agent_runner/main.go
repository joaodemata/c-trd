// agent_runner ejecuta los agentes de c-trd sobre la cola de tesis. Lo lanza el cron del VPS los jueves en la noche,
// antes de que se reinicie el uso semanal del plan de Claude (viernes 1am hora local). Usa Claude Code en modo headless (claude -p), que debe tener la sesion iniciada
// en el servidor, y la API de c-trd con el usuario agente (claude).
//
// Variables de entorno:
//
//	CTRD_AGENT_API_URL       requerida, ej: https://api.dev.example.com
//	CTRD_AGENT_PASSWORD      requerida, contraseña del usuario agente
//	CTRD_AGENT_USERNAME      opcional, por defecto "claude"
//	CTRD_AGENT_CLAUDE_BIN    opcional, por defecto "claude"
//	CTRD_AGENT_MODEL         opcional, modelo de claude -p (vacio usa el del plan)
//	CTRD_AGENT_MAX_ATTEMPTS  opcional, intentos por agente, por defecto 3
//
// Antes de las tesis corre la empresa de agentes (analistas y CEO), que propone tesis y propuestas nuevas. Flags:
//
//	-company-only  solo la empresa, no toma tesis de la cola
//	-skip-company  solo las tesis de la cola, sin la empresa
//	-dry-run       solo la empresa y sin crear nada: imprime sus salidas en JSON por la salida estandar (usa el plan de Claude)
//	-judge-only    solo la fase del Financial Judge, sin la empresa ni las tesis
//	-judge-wait    espera maxima de los backtests en cola en la fase del juez (por defecto 15m)
//
// Despues de las tesis corre la fase del Financial Judge: juzga el backtest de los triggers que esperan al agente
// financiero y, si pide cambios, los agentes corrigen el trigger. Si las tesis se detienen (ej: se acabo el plan de
// Claude) la fase no corre
//
// Con -poll ejecuta la corrida a demanda pendiente mas antigua que pidio el super usuario (POST
// /operation/create/agent_run_request): la empresa de agentes o los agentes de las tesis con la fase del juez. Lo lanza
// el cron del host cada pocos minutos; si no hay ninguna pendiente termina sin llamar a Claude y sin escribir en el log
//
// Con -snapshot-only solo arma el snapshot de la empresa de agentes, lo imprime en JSON por la salida estandar y
// termina sin tocar la cola de tesis ni llamar a Claude (sirve para revisar que datos veran los agentes)
package main

import (
	"context"
	"encoding/json"
	"flag"
	"log"
	"os"
	"strconv"
	"time"

	"c_trd/agents"
	cmm "c_trd/common"
)

func main() {
	snapshotOnly := flag.Bool("snapshot-only", false, "imprime el snapshot de la empresa de agentes y termina")
	companyOnly := flag.Bool("company-only", false, "corre la empresa de agentes y termina sin tomar tesis")
	skipCompany := flag.Bool("skip-company", false, "procesa las tesis sin correr la empresa de agentes")
	dryRun := flag.Bool("dry-run", false, "corre la empresa de agentes sin crear nada e imprime sus salidas")
	judgeOnly := flag.Bool("judge-only", false, "corre solo la fase del Financial Judge")
	poll := flag.Bool("poll", false, "ejecuta la corrida a demanda pendiente mas antigua y termina")
	judgeWait := flag.Duration("judge-wait", agents.DefaultJudgeWait, "espera maxima de los backtests en cola en la fase del juez")
	flag.Parse()
	if *skipCompany && (*companyOnly || *dryRun) {
		log.Fatal("[AGENTS] -skip-company no se puede usar con -company-only ni con -dry-run")
	}
	if *judgeOnly && (*companyOnly || *dryRun || *skipCompany) {
		log.Fatal("[AGENTS] -judge-only no se puede usar con -company-only, -dry-run ni -skip-company")
	}
	if *poll && (*companyOnly || *dryRun || *skipCompany || *judgeOnly || *snapshotOnly) {
		log.Fatal("[AGENTS] -poll no se puede usar con otros modos")
	}
	if *judgeWait <= 0 {
		log.Fatal("[AGENTS] -judge-wait debe ser mayor a 0")
	}

	apiURL := os.Getenv("CTRD_AGENT_API_URL")
	password := os.Getenv("CTRD_AGENT_PASSWORD")
	if apiURL == "" || password == "" {
		log.Fatal("[AGENTS] CTRD_AGENT_API_URL y CTRD_AGENT_PASSWORD son requeridas")
	}

	username := envOrDefault("CTRD_AGENT_USERNAME", "claude")
	maxAttempts, convErr := strconv.Atoi(envOrDefault("CTRD_AGENT_MAX_ATTEMPTS", "3"))
	if convErr != nil || maxAttempts < 1 || maxAttempts > 5 {
		log.Fatal("[AGENTS] CTRD_AGENT_MAX_ATTEMPTS debe ser un numero entre 1 y 5")
	}

	// Limite total de la corrida: la empresa (agents.CompanyTimeout), cmm.AgentThesesPerRun tesis con sus reintentos y la
	// fase del juez. Si vence, las tesis que faltan vuelven a la cola y los triggers sin juzgar siguen esperando
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Hour)
	defer cancel()

	client := agents.NewCtrdClient(apiURL)
	if err := client.Login(ctx, username, password); !err.IsEmtpy() {
		log.Fatalf("[AGENTS] Login de %s fallo: %s", username, err.Message)
	}

	if *snapshotOnly {
		printSnapshot(ctx, client)
		return
	}

	llm := agents.ClaudeCLI{Bin: envOrDefault("CTRD_AGENT_CLAUDE_BIN", "claude"), Model: os.Getenv("CTRD_AGENT_MODEL")}
	err := cmm.NewEmptyErrorHandler()

	runner := agents.Runner{Client: client, LLM: llm, MaxAttempts: maxAttempts, JudgeWait: *judgeWait}
	webLLM := llm
	webLLM.AllowedTools = []string{"WebSearch"}
	webLLM.MaxTurns = agents.WebSearchMaxTurns
	company := agents.Company{Client: client, LLM: llm, WebLLM: webLLM, MaxAttempts: maxAttempts, DryRun: *dryRun}

	if *poll {
		pollRequest(ctx, client, &company, &runner)
		return
	}

	if !*skipCompany && !*judgeOnly {
		var result agents.CompanyResult
		result, err = company.RunCompany(ctx)
		if *dryRun {
			printJSON(result)
		}
		if !err.IsEmtpy() {
			log.Printf("[AGENTS] La empresa de agentes fallo (%s): %s", err.TrackingCode, err.Message)
		}
	}

	// Si la empresa falla, las tesis de la cola se procesan igual
	if !*companyOnly && !*dryRun && !*judgeOnly {
		err = runner.Run(ctx)
	}

	// El juez corre si las tesis terminaron sin un fallo fatal (Claude o c-trd caidos)
	if !*companyOnly && !*dryRun && err.IsEmtpy() {
		err = runner.Judge(ctx)
	}

	if errLogout := client.Logout(context.Background()); !errLogout.IsEmtpy() {
		log.Printf("[AGENTS] Logout fallo: %s", errLogout.Message)
	}
	if !err.IsEmtpy() {
		log.Fatalf("[AGENTS] Corrida detenida (%s): %s", err.TrackingCode, err.Message)
	}
	log.Println("[AGENTS] Corrida terminada")
}

// pollRequest ejecuta la corrida a demanda pendiente mas antigua y cierra la sesion. Sin pendientes no escribe en el log
func pollRequest(ctx context.Context, client *agents.CtrdClient, company *agents.Company, runner *agents.Runner) {
	requests := agents.RequestRunner{Client: client, Company: company, Runner: runner}
	found, err := requests.Poll(ctx)
	if errLogout := client.Logout(context.Background()); !errLogout.IsEmtpy() {
		log.Printf("[AGENTS] Logout fallo: %s", errLogout.Message)
	}
	if !err.IsEmtpy() {
		log.Fatalf("[AGENTS] Corrida a demanda detenida (%s): %s", err.TrackingCode, err.Message)
	}
	if found {
		log.Println("[AGENTS] Corrida a demanda terminada")
	}
}

// printSnapshot arma el snapshot, lo imprime en JSON y cierra la sesion
func printSnapshot(ctx context.Context, client *agents.CtrdClient) {
	snapshot, err := agents.BuildSnapshot(ctx, client, time.Now().UTC())
	if errLogout := client.Logout(context.Background()); !errLogout.IsEmtpy() {
		log.Printf("[AGENTS] Logout fallo: %s", errLogout.Message)
	}
	if !err.IsEmtpy() {
		log.Fatalf("[AGENTS] No se pudo armar el snapshot (%s): %s", err.TrackingCode, err.Message)
	}

	printJSON(snapshot)
	log.Printf("[AGENTS] Snapshot: %d señales, %d triggers con rendimiento, recortado: %v", len(snapshot.Signals), len(snapshot.Performance), snapshot.Truncated)
}

// printJSON imprime value en JSON por la salida estandar (los logs van por la salida de error)
func printJSON(value any) {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(value); err != nil {
		log.Fatalf("[AGENTS] No se pudo imprimir el JSON: %v", err)
	}
}

func envOrDefault(name string, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
