// Prepara la base de datos para las notificaciones: catalogos TYPE_NOTIFICATION (oportunidad, sistema, revision,
// corrida de agentes, backtest, condicion, portafolio, resumen, seguridad y frontend),
// NOTIFICATION_STATUS (pendiente, enviada y fallida) e indices de notifications.
// Los ids son fijos para que el catalogo sea el mismo en todos los ambientes (mismos valores que common/constants.go).
// Se puede ejecutar varias veces: los catalogos se crean si faltan y si existen no se tocan; createIndex no hace nada
// si el indice ya existe con las mismas opciones.
//
//   mongosh "mongodb://localhost:27017/ctrd" --file scripts/create_notification_catalogs.js

const CATALOGS = [
  {
    _id: ObjectId("6b1054a359b1f285061741f0"),
    type_catalog: "TYPE_NOTIFICATION",
    tag: "OPPORTUNITY",
    name: "Oportunidad",
    description: "Una oportunidad se creo o cambio de status (activa, finalizada, expirada o cancelada).",
  },
  {
    _id: ObjectId("6b1054a3f5ba70bf295b6b4f"),
    type_catalog: "TYPE_NOTIFICATION",
    tag: "SYSTEM",
    name: "Sistema",
    description: "Aviso del sistema: errores de proveedores, cronjobs o runners.",
  },
  {
    _id: ObjectId("6b1054a3db1d4d047ea2f257"),
    type_catalog: "TYPE_NOTIFICATION",
    tag: "REVIEW",
    name: "Revision",
    description: "Hay condiciones o triggers de los agentes pendientes de aprobacion del super usuario.",
  },
  {
    _id: ObjectId("6b105534b5b881ecb433e17a"),
    type_catalog: "TYPE_NOTIFICATION",
    tag: "AGENT_RUN",
    name: "Corrida de agentes",
    description: "Termino la corrida de los agentes: tesis procesadas, fallidas o que requieren informacion.",
  },
  {
    _id: ObjectId("6b1055344ad7533db5c38bff"),
    type_catalog: "TYPE_NOTIFICATION",
    tag: "BACKTEST",
    name: "Backtest",
    description: "Termino una corrida de backtest, exitosa o fallida.",
  },
  {
    _id: ObjectId("6b10553415f9179a253171a2"),
    type_catalog: "TYPE_NOTIFICATION",
    tag: "CONDITION",
    name: "Condicion",
    description: "Una condicion se cumplio sin activar aun su oportunidad o una condicion de webhook expiro por falta de heartbeat.",
  },
  {
    _id: ObjectId("6b1055358d59b0a5fb096475"),
    type_catalog: "TYPE_NOTIFICATION",
    tag: "PORTFOLIO",
    name: "Portafolio",
    description: "Se registro una transaccion o una posicion supero un umbral de ganancia o perdida.",
  },
  {
    _id: ObjectId("6b10553525aa7853f840f71a"),
    type_catalog: "TYPE_NOTIFICATION",
    tag: "DIGEST",
    name: "Resumen",
    description: "Resumen semanal de oportunidades activas, en curso y expiradas y de revisiones pendientes.",
  },
  {
    _id: ObjectId("6b10553595b7379f5f553ec8"),
    type_catalog: "TYPE_NOTIFICATION",
    tag: "SECURITY",
    name: "Seguridad",
    description: "Nueva sesion o varios intentos fallidos de inicio de sesion.",
  },
  {
    _id: ObjectId("6b105c95cd51b3497ca76ff9"),
    type_catalog: "TYPE_NOTIFICATION",
    tag: "FRONTEND",
    name: "Frontend",
    description: "Aviso que el frontend muestra al usuario dueño de la notificacion.",
  },
  {
    _id: ObjectId("6b0f16c611a586c71b29eb8c"),
    type_catalog: "NOTIFICATION_STATUS",
    tag: "NOTIFICATION-PENDING",
    name: "Pendiente",
    description: "La notificacion espera a ser enviada.",
  },
  {
    _id: ObjectId("6b0f16c6338fdd2fc09dcd5b"),
    type_catalog: "NOTIFICATION_STATUS",
    tag: "NOTIFICATION-SENT",
    name: "Enviada",
    description: "El proveedor confirmo el envio de la notificacion.",
  },
  {
    _id: ObjectId("6b0f16c655ee39327b50f3fa"),
    type_catalog: "NOTIFICATION_STATUS",
    tag: "NOTIFICATION-FAILED",
    name: "Fallida",
    description: "La notificacion no se pudo enviar, el error queda en la notificacion.",
  },
];

const now = new Date();
const audit = {
  core_db: db.getName(),
  core_version: "1.0.0",
  user_db: process.env.JM_CTRD_MDB_USER || "",
  schema_db: "1.0.0",
};

for (const catalog of CATALOGS) {
  const result = db.catalogs.updateOne(
    { _id: catalog._id },
    {
      $setOnInsert: {
        ...catalog,
        configs: {},
        last_updated_at: now,
        created_date: now,
        logical_delete: false,
        ...audit,
      },
    },
    { upsert: true },
  );
  print(
    `${catalog.type_catalog} ${catalog.tag}: ${result.upsertedCount === 1 ? "creado" : "ya existia"}`,
  );
}

// Un solo mensaje por evento: el insert de un evento repetido falla con llave duplicada
db.notifications.createIndex({ dedup_key: 1 }, { name: "uniq_notifications_dedup_key", unique: true });

// Cola de envio (pendientes y fallidas mas antiguas) e historial de cada usuario
db.notifications.createIndex({ tag_status: 1, created_date: 1 }, { name: "idx_notifications_status_created" });
db.notifications.createIndex({ id_user: 1, created_date: -1 }, { name: "idx_notifications_user_created" });

// Notificaciones del frontend del usuario de la sesion (/list/my_notifications)
db.notifications.createIndex(
  { id_user: 1, tag_type_notification: 1, created_date: -1 },
  { name: "idx_notifications_user_type_created" },
);

print("Catalogos e indices de notificaciones listos");
