// Borra (borrado logico) la accion HEDGING del catalogo TYPE_ACTION: el codigo ya no la reconoce y los agentes no la usan.
// Las rutas y los agentes solo leen los catalogos sin borrado logico, asi que deja de ofrecerse y de aceptarse.
//
// Por defecto solo muestra lo que haria (dry run). Con CTRD_APPLY=1 aplica los cambios.
// Si hay registros vivos con esa accion (triggers, oportunidades o tesis en cola) no borra nada: cambielos o eliminelos
// antes. Los registros historicos no se tocan. Se puede ejecutar varias veces.
//
// PowerShell, una vez por ambiente:
//   mongosh "mongodb://<user>:<password>@localhost:27018/ctrd_dev?authSource=admin&directConnection=true" --file scripts/delete_hedging_action.js
//   $env:CTRD_APPLY = "1"; mongosh "..." --file scripts/delete_hedging_action.js; Remove-Item Env:CTRD_APPLY

const ACTION = "HEDGING";
const apply = process.env.CTRD_APPLY === "1";
const catalogFilter = { type_catalog: "TYPE_ACTION", tag: ACTION, logical_delete: false };

print(`Base de datos: ${db.getName()}`);

const catalogs = db.catalogs.find(catalogFilter).toArray();
print(`Catalogos ${ACTION}: ${catalogs.length}`);
catalogs.forEach((catalog) => print(`  ${catalog._id} ${catalog.name}`));

// Registros vivos que quedarian con una accion sin sentido conocido
const live = [
  ["triggers", { tag_action: ACTION, logical_delete: false, tag_status: { $nin: ["STATUS-DEAD", "STATUS-NOT-APPROVED"] } }],
  ["opportunities", { tag_action: ACTION, logical_delete: false, tag_status: { $in: ["OPPORTUNITY-ONGOING", "OPPORTUNITY-ACTIVE"] } }],
  ["agent_theses", { tag_action: ACTION, logical_delete: false, tag_status: { $in: ["THESIS-PENDING", "THESIS-PROCESSING"] } }],
];
let blocking = 0;
live.forEach(([collection, filter]) => {
  const records = db.getCollection(collection).find(filter, { tag: 1, tag_status: 1 }).toArray();
  blocking += records.length;
  print(`${collection} vivos con ${ACTION}: ${records.length}`);
  records.forEach((record) => print(`  ${record._id} ${record.tag || ""} ${record.tag_status}`));
});

if (catalogs.length === 0) {
  print("Nada que borrar.");
} else if (blocking > 0) {
  print("No se borro nada: hay registros vivos con la accion.");
} else if (!apply) {
  print("Dry run: no se cambio nada. Ejecute con CTRD_APPLY=1 para aplicar.");
} else {
  const result = db.catalogs.updateMany(catalogFilter, { $set: { logical_delete: true, last_updated_at: new Date() } });
  print(`Listo: ${result.modifiedCount} catalogo(s) ${ACTION} con borrado logico.`);
}

const remaining = db.catalogs.find({ type_catalog: "TYPE_ACTION", logical_delete: false }).toArray().map((catalog) => catalog.tag).sort();
print(`Acciones vigentes: ${remaining.join(", ")}`);
