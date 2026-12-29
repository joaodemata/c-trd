// Unica definicion de los indices de la base. El deploy (.github/workflows/deploy.yml) la ejecuta en cada despliegue
// antes de levantar la API; tambien se puede ejecutar a mano en cualquier ambiente.
//
// Por cada indice:
//   - Si existe con la misma definicion (por nombre o, si se creo a mano con otro nombre, por sus campos) no hace nada
//   - Si no existe lo crea
//   - Si existe con otra definicion no lo toca y lo reporta como conflicto: hay que corregirlo a mano (dropIndex y
//     volver a ejecutar). Nunca se borra un indice automaticamente
// Si algun indice falla (conflicto o datos duplicados en un indice unico) termina con codigo 1 y el deploy se detiene.
//
// Para agregar un indice: agregarlo a INDEXES y desplegar. Los indices que no estan en INDEXES no se tocan.
//
//   mongosh "mongodb://localhost:27017/ctrd" --file scripts/ensure_indexes.js
//   mongosh "mongodb://localhost:27017/ctrd" --eval "var DRY_RUN = true" --file scripts/ensure_indexes.js   # solo reporta

// Mismo valor que common/constants.go (privilegio del super usuario)
const SUPER_USER_PRIVILEGE_ID = ObjectId("6ae38e7bb1bb56b09f96ce13");

const INDEXES = [
  // --- users y sessions ---
  // username y email unicos entre los usuarios no borrados (email solo cuando existe, puede ser null)
  { collection: "users", key: { username: 1 }, options: { name: "uniq_users_username", unique: true, partialFilterExpression: { logical_delete: false } } },
  {
    collection: "users",
    key: { email: 1 },
    options: { name: "uniq_users_email", unique: true, partialFilterExpression: { email: { $type: "string" }, logical_delete: false } },
  },
  // Solo un super usuario no borrado
  {
    collection: "users",
    key: { id_type_privilege: 1 },
    options: {
      name: "uniq_users_super_user",
      unique: true,
      partialFilterExpression: { id_type_privilege: SUPER_USER_PRIVILEGE_ID, logical_delete: false },
    },
  },
  // Las sesiones se buscan por el hash del token, el TTL borra las vencidas y el logout general borra por usuario
  { collection: "sessions", key: { token_hash: 1 }, options: { name: "uniq_sessions_token_hash", unique: true } },
  { collection: "sessions", key: { expires_at: 1 }, options: { name: "ttl_sessions_expires_at", expireAfterSeconds: 0 } },
  { collection: "sessions", key: { id_user: 1 }, options: { name: "idx_sessions_id_user" } },

  // --- catalogs y assets ---
  { collection: "catalogs", key: { tag: 1, type_catalog: 1 }, options: { name: "tag_1_type_catalog_1" } },
  { collection: "assets", key: { tag: 1, id_type_asset: 1 }, options: { name: "tag_1_id_type_asset_1" } },

  // --- conditions ---
  // Condiciones que el cronjob debe evaluar
  {
    collection: "conditions",
    key: { is_webhook_only: 1, is_processing: 1, logical_delete: 1, next_execution_at: 1 },
    options: { name: "idx_cond_cron_schedule" },
  },

  // --- triggers ---
  // Un tag y un webhook por trigger vigente (las versiones reemplazadas quedan con borrado logico). SOPRE022 y SOPRE045
  { collection: "triggers", key: { tag: 1 }, options: { name: "uniq_trigger_tag_active", unique: true, partialFilterExpression: { logical_delete: false } } },
  {
    collection: "triggers",
    key: { id_webhook: 1 },
    options: {
      name: "uniq_trigger_webhook_active",
      unique: true,
      partialFilterExpression: { logical_delete: false, id_webhook: { $exists: true } },
    },
  },

  // --- opportunities ---
  // Una sola oportunidad en curso o activa por trigger: el insert repetido falla con SOPRE021
  {
    collection: "opportunities",
    key: { id_trigger: 1 },
    options: {
      name: "uniq_opp_trigger_open",
      unique: true,
      partialFilterExpression: { tag_status: { $in: ["OPPORTUNITY-ONGOING", "OPPORTUNITY-ACTIVE"] }, logical_delete: false },
    },
  },
  // Expiracion y finalizacion (cronjobs), cascada de condiciones y triggers y listado
  { collection: "opportunities", key: { tag_status: 1, logical_delete: 1, expiration_date: 1 }, options: { name: "idx_opp_status_expiration" } },
  { collection: "opportunities", key: { "conditions.id_condition": 1, tag_status: 1, logical_delete: 1 }, options: { name: "idx_opp_condition_status" } },
  { collection: "opportunities", key: { id_trigger: 1, tag_status: 1, logical_delete: 1 }, options: { name: "idx_opp_trigger_status" } },
  { collection: "opportunities", key: { logical_delete: 1, created_date: -1 }, options: { name: "idx_opp_list_created" } },

  // --- condition_evaluations ---
  // Historia de cada condicion para reconstruir su estado en el pasado
  { collection: "condition_evaluations", key: { id_condition: 1, executed_at: 1 }, options: { name: "idx_condition_evaluations_condition_executed" } },

  // --- agentes ---
  // La corrida toma las tesis pendientes mas antiguas (FIFO), el listado filtra por status y el cupo semanal por usuario
  { collection: "agent_theses", key: { tag_status: 1, created_date: 1 }, options: { name: "idx_agent_theses_status_created" } },
  { collection: "agent_theses", key: { id_user: 1, created_date: -1 }, options: { name: "idx_agent_theses_user_created" } },
  { collection: "agent_runs", key: { id_thesis: 1, started_at: -1 }, options: { name: "idx_agent_runs_thesis_started" } },
  { collection: "agent_runs", key: { started_at: -1 }, options: { name: "idx_agent_runs_started" } },
  // La revision de una condicion o un trigger se guarda en la corrida que lo creo
  { collection: "agent_runs", key: { id_trigger: 1 }, options: { name: "idx_agent_runs_trigger" } },
  { collection: "agent_runs", key: { id_conditions: 1 }, options: { name: "idx_agent_runs_conditions" } },
  // Bandeja de revision (/list/agent_proposals): por status o por tipo, las mas recientes primero
  { collection: "agent_proposals", key: { tag_status: 1, created_date: -1 }, options: { name: "idx_agent_proposals_status_created" } },
  { collection: "agent_proposals", key: { tag_type: 1, created_date: -1 }, options: { name: "idx_agent_proposals_type_created" } },
  // Instrucciones del super usuario: el snapshot lee las pendientes (las mas antiguas primero) y el listado filtra por status
  { collection: "agent_instructions", key: { tag_status: 1, created_date: 1 }, options: { name: "idx_agent_instructions_status_created" } },
  // Corridas a demanda: el runner toma la pendiente mas antigua, una abierta por flujo y el cupo diario por fecha
  { collection: "agent_run_requests", key: { tag_status: 1, created_date: 1 }, options: { name: "idx_agent_run_requests_status_created" } },
  { collection: "agent_run_requests", key: { tag_flow: 1, tag_status: 1 }, options: { name: "idx_agent_run_requests_flow_status" } },
  { collection: "agent_run_requests", key: { created_date: -1 }, options: { name: "idx_agent_run_requests_created" } },

  // --- backtesting ---
  // Un dataset vivo por asset y temporalidad: el upsert de la subida lo busca por estos campos
  {
    collection: "backtest_datasets",
    key: { id_asset: 1, id_candlestick_timeframe: 1 },
    options: { name: "uniq_backtest_datasets_asset_timeframe", unique: true, partialFilterExpression: { logical_delete: false } },
  },
  { collection: "backtest_datasets", key: { last_updated_at: -1 }, options: { name: "idx_backtest_datasets_updated" } },
  // Cola del backtester (la corrida en cola mas antigua) y listados
  { collection: "backtest_runs", key: { tag_status: 1, created_date: 1 }, options: { name: "idx_backtest_runs_status_created" } },
  { collection: "backtest_runs", key: { id_trigger: 1, created_date: -1 }, options: { name: "idx_backtest_runs_trigger_created" } },
  { collection: "backtest_runs", key: { id_dataset: 1, created_date: -1 }, options: { name: "idx_backtest_runs_dataset_created" } },
  { collection: "backtest_runs", key: { created_date: -1 }, options: { name: "idx_backtest_runs_created" } },

  // --- notifications ---
  // Un solo mensaje por evento: el insert de un evento repetido falla con llave duplicada
  { collection: "notifications", key: { dedup_key: 1 }, options: { name: "uniq_notifications_dedup_key", unique: true } },
  // Cola de envio (pendientes y fallidas mas antiguas) e historial de cada usuario
  { collection: "notifications", key: { tag_status: 1, created_date: 1 }, options: { name: "idx_notifications_status_created" } },
  { collection: "notifications", key: { id_user: 1, created_date: -1 }, options: { name: "idx_notifications_user_created" } },
  // Notificaciones del frontend del usuario de la sesion (/list/my_notifications)
  {
    collection: "notifications",
    key: { id_user: 1, tag_type_notification: 1, created_date: -1 },
    options: { name: "idx_notifications_user_type_created" },
  },
];

// Opciones que se comparan entre el indice esperado y el existente
const COMPARED_OPTIONS = ["unique", "sparse", "expireAfterSeconds", "partialFilterExpression"];

const dryRun = typeof DRY_RUN !== "undefined" && DRY_RUN === true;

// canonical texto comparable de un valor. Ordena las llaves de los objetos (el orden de los campos de un filtro no
// cambia su significado) salvo en la llave del indice, donde el orden si importa
function canonical(value, keepOrder) {
  if (Array.isArray(value)) {
    return "[" + value.map((item) => canonical(item, false)).join(",") + "]";
  }
  // Los documentos que retorna el servidor no son objetos planos de JS; los tipos BSON (ObjectId, Long...) tienen
  // _bsontype y se comparan con EJSON
  if (value !== null && typeof value === "object" && value._bsontype === undefined && !(value instanceof Date)) {
    const keys = keepOrder ? Object.keys(value) : Object.keys(value).sort();
    return "{" + keys.map((key) => JSON.stringify(key) + ":" + canonical(value[key], false)).join(",") + "}";
  }
  return EJSON.stringify(value, { relaxed: true });
}

// definition llave y opciones comparables del indice
function definition(key, options) {
  const compared = {};
  for (const option of COMPARED_OPTIONS) {
    if (options[option] !== undefined) {
      compared[option] = options[option];
    }
  }
  return canonical(key, true) + " " + canonical(compared, false);
}

const summary = { existing: 0, created: 0, wouldCreate: 0, conflicts: 0, errors: 0 };

print(`Indices de la base ${db.getName()}${dryRun ? " (DRY_RUN: no se crea nada)" : ""}`);

// En una base nueva las colecciones aun no existen: no tienen indices y createIndex las crea
const collectionNames = db.getCollectionNames();

for (const index of INDEXES) {
  const label = `${index.collection}.${index.options.name}`;
  const collection = db.getCollection(index.collection);
  const existing = collectionNames.includes(index.collection) ? collection.getIndexes() : [];
  const wanted = definition(index.key, index.options);

  const byName = existing.find((current) => current.name === index.options.name);
  const byKey = existing.find((current) => canonical(current.key, true) === canonical(index.key, true));
  const current = byName || byKey;

  if (current) {
    if (definition(current.key, current) === wanted) {
      summary.existing++;
      const renamed = current.name !== index.options.name ? ` (existe con el nombre ${current.name})` : "";
      print(`  ok        ${label}${renamed}`);
      continue;
    }

    summary.conflicts++;
    print(`  CONFLICTO ${label}: existe ${current.name} con otra definicion`);
    print(`            esperado: ${wanted}`);
    print(`            actual:   ${definition(current.key, current)}`);
    continue;
  }

  if (dryRun) {
    summary.wouldCreate++;
    print(`  falta     ${label}`);
    continue;
  }

  try {
    collection.createIndex(index.key, index.options);
    summary.created++;
    print(`  creado    ${label}`);
  } catch (error) {
    // Ej: datos duplicados que no permiten un indice unico
    summary.errors++;
    print(`  ERROR     ${label}: ${error.message}`);
  }
}

print(
  `Listos: ${summary.existing} existentes, ${summary.created} creados` +
    (dryRun ? `, ${summary.wouldCreate} por crear` : "") +
    `, ${summary.conflicts} conflictos, ${summary.errors} errores`,
);

if (summary.conflicts > 0 || summary.errors > 0) {
  quit(1);
}
