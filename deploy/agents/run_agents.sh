#!/usr/bin/env bash
# Ejecuta los agentes de c-trd sobre la cola de tesis de un entorno. Lo llama el cron del usuario ctrd-agent los
# jueves en la noche y, con -poll, cada pocos minutos para las corridas a demanda que pide el super usuario (ver
# deploy/README.md, seccion Agents). El deploy copia este script y el binario a /opt/ctrd/agents.
#
# Uso: run_agents.sh <dev|qa|sandbox|prod> [flags del agent_runner, ej: -poll]
set -euo pipefail

ENV_NAME="${1:?uso: run_agents.sh <dev|qa|sandbox|prod> [flags]}"
shift
POLL=false
for arg in "$@"; do
  if [ "$arg" = "-poll" ]; then
    POLL=true
  fi
done
BASE_DIR="/opt/ctrd/agents"
BIN="${BASE_DIR}/bin/agent_runner-${ENV_NAME}"
ENV_FILE="${BASE_DIR}/env/${ENV_NAME}.env"
LOG_DIR="${BASE_DIR}/logs"

mkdir -p "$LOG_DIR"
LOG_FILE="${LOG_DIR}/${ENV_NAME}-$(date -u +%Y%m%d).log"
exec >>"$LOG_FILE" 2>&1
# Con -poll solo escribe en el log si hubo una corrida (el binario no escribe nada si no habia pedidos)
if [ "$POLL" = false ]; then
  echo "=== $(date -u +%FT%TZ) inicio ${ENV_NAME}"
fi

if [ ! -x "$BIN" ]; then
  echo "No existe ${BIN}: haga un deploy de la rama del entorno"
  exit 1
fi
if [ ! -r "$ENV_FILE" ]; then
  echo "No existe ${ENV_FILE} (copie deploy/env/agents.env.example)"
  exit 1
fi

# Variables del runner (CTRD_AGENT_*) y, si se usa, el token de Claude Code (CLAUDE_CODE_OAUTH_TOKEN)
set -a
# shellcheck disable=SC1090
. "$ENV_FILE"
set +a

# claude queda en ~/.local/bin con el instalador nativo
export PATH="${HOME}/.local/bin:${PATH}"

# Una sola corrida por entorno a la vez. -poll no espera: si hay otra corrida, el pedido se toma en la siguiente
# consulta. La corrida del jueves espera hasta 7 horas a que termine una a demanda (cada corrida dura como maximo 6)
LOCK_FILE="/tmp/ctrd-agents-${ENV_NAME}.lock"
LOCK_BUSY=75
status=0
if [ "$POLL" = true ]; then
  flock -n -E "$LOCK_BUSY" "$LOCK_FILE" "$BIN" "$@" || status=$?
  if [ "$status" -eq "$LOCK_BUSY" ]; then
    exit 0
  fi
  if [ "$status" -ne 0 ]; then
    echo "=== $(date -u +%FT%TZ) poll ${ENV_NAME} (exit ${status})"
  fi
else
  flock -w 25200 -E "$LOCK_BUSY" "$LOCK_FILE" "$BIN" "$@" || status=$?
  if [ "$status" -eq "$LOCK_BUSY" ]; then
    echo "Otra corrida siguio ocupando el entorno por 7 horas: no se ejecuto"
  fi
  echo "=== $(date -u +%FT%TZ) fin ${ENV_NAME} (exit ${status})"
fi

# Logs de mas de 8 semanas
find "$LOG_DIR" -name '*.log' -mtime +56 -delete
exit "$status"
