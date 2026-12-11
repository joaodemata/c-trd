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
)

func main() {
	snapshotOnly := flag.Bool("snapshot-only", false, "imprime el snapshot de la empresa de agentes y termina")
	flag.Parse()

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

	// Limite total de la corrida: cmm.AgentThesesPerRun tesis con sus reintentos. Si vence, las tesis que faltan
	// vuelven a la cola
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

	runner := agents.Runner{
		Client:      client,
		LLM:         agents.ClaudeCLI{Bin: envOrDefault("CTRD_AGENT_CLAUDE_BIN", "claude"), Model: os.Getenv("CTRD_AGENT_MODEL")},
		MaxAttempts: maxAttempts,
	}

	err := runner.Run(ctx)
	if errLogout := client.Logout(context.Background()); !errLogout.IsEmtpy() {
		log.Printf("[AGENTS] Logout fallo: %s", errLogout.Message)
	}
	if !err.IsEmtpy() {
		log.Fatalf("[AGENTS] Corrida detenida (%s): %s", err.TrackingCode, err.Message)
	}
	log.Println("[AGENTS] Corrida terminada")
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

	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	if errEncode := encoder.Encode(snapshot); errEncode != nil {
		log.Fatalf("[AGENTS] No se pudo imprimir el snapshot: %v", errEncode)
	}
	log.Printf("[AGENTS] Snapshot: %d señales, %d triggers con rendimiento, recortado: %v", len(snapshot.Signals), len(snapshot.Performance), snapshot.Truncated)
}

func envOrDefault(name string, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
