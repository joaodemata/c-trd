// Borra (borrado logico) las oportunidades del trigger HEARTBEAT ("HEARTBEAT FROM TRADING VIEW"): solo comprueban que
// TradingView llega al hook y ensucian el listado y el rendimiento que leen los agentes.
//
// No toca el trigger: mientras siga activo creara oportunidades nuevas, y se puede volver a ejecutar para limpiarlas.
// Las que tengan transacciones de portafolio ligadas no se borran, solo se muestran.
//
// Una vez por ambiente:
//   mongosh "mongodb://<user>:<password>@localhost:27018/ctrd_prod?authSource=admin&directConnection=true" --file scripts/delete_heartbeat_opportunities.js

const TRIGGER = "HEARTBEAT";
// Coincidencia exacta por tag o por nombre, para no tocar otros triggers
const filter = { $or: [{ tag_trigger: TRIGGER }, { trigger: TRIGGER }], logical_delete: false };

print(`Base de datos: ${db.getName()}`);

const opportunities = db.opportunities.find(filter, { tag_trigger: 1, trigger: 1, tag_status: 1 }).toArray();
print(`Oportunidades de ${TRIGGER}: ${opportunities.length}`);

const groups = {};
opportunities.forEach((opportunity) => {
  const key = `${opportunity.tag_trigger} | ${opportunity.trigger} | ${opportunity.tag_status}`;
  groups[key] = (groups[key] || 0) + 1;
});
Object.keys(groups).sort().forEach((key) => print(`  ${key}: ${groups[key]}`));

const ids = opportunities.map((opportunity) => opportunity._id);
const linked = db.portfolio_transactions.distinct("id_opportunity", { id_opportunity: { $in: ids }, logical_delete: false });
if (linked.length > 0) {
  print(`No se borran ${linked.length} con transacciones de portafolio: ${linked.join(", ")}`);
}

const result = db.opportunities.updateMany(
  { _id: { $in: ids, $nin: linked }, logical_delete: false },
  { $set: { logical_delete: true, last_updated_at: new Date() } }
);
print(`Listo: ${result.modifiedCount} oportunidad(es) con borrado logico.`);
