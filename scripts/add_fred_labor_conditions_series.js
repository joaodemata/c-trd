// Permite 2 series en el parametro series_id de la API FRED-SERIES-OBSERVATIONS que ya existe: solicitudes iniciales de
// subsidio por desempleo (ICSA) y condiciones financieras de la FED de Chicago (NFCI). No cambia las opciones existentes
// ni crea condiciones. Las 2 son semanales: las condiciones que las usen deben enviar units = lin, frequency = m y
// aggregation_method = avg. El mes en curso puede llegar sin valor ("."), asi que limit trae un punto util menos.
// Se puede ejecutar varias veces, solo agrega las que faltan.
//
// Una vez por ambiente:
//   mongosh "mongodb://<user>:<password>@localhost:27018/ctrd_dev?authSource=admin&directConnection=true" --file scripts/add_fred_labor_conditions_series.js

const API_TAG = "FRED-SERIES-OBSERVATIONS";
const PARAMETER = "series_id";
const NEW_SERIES = [
  { value: "ICSA", label: "Solicitudes iniciales de subsidio por desempleo" },
  { value: "NFCI", label: "Condiciones financieras (FED de Chicago, 0 = media historica)" },
];
// Valores que deben aceptar los otros parametros para leer las series nuevas
const REQUIRED_OPTIONS = { units: ["lin"], frequency: ["m"], aggregation_method: ["avg"], limit: ["6", "12"] };

print(`Base de datos: ${db.getName()}`);

const apis = db.apis.find({ tag: API_TAG, logical_delete: false }).toArray();
if (apis.length !== 1) {
  print(`Se esperaba 1 API con tag ${API_TAG} y hay ${apis.length}`);
  quit(1);
}
const api = apis[0];
const findParameter = (name) => (api.parameters || []).find((parameter) => parameter.name === name);

const series = findParameter(PARAMETER);
if (!series || !series.options || series.options.source !== "STATIC" || !Array.isArray(series.options.values)) {
  print(`El parametro ${PARAMETER} no existe o sus opciones no son STATIC, no se cambio nada.`);
  quit(1);
}

Object.entries(REQUIRED_OPTIONS).forEach(([name, values]) => {
  const parameter = findParameter(name);
  const options = parameter && parameter.options;
  values.forEach((value) => {
    if (!parameter || (options && options.source === "STATIC" && !options.values.some((option) => option.value === value))) {
      print(`AVISO: el parametro ${name} no acepta ${value}, las series nuevas lo necesitan.`);
    }
  });
});

// Cada serie se agrega solo si aun no esta, en la misma operacion que lo comprueba
let added = 0;
NEW_SERIES.forEach((option) => {
  const result = db.apis.updateOne(
    { _id: api._id, parameters: { $elemMatch: { name: PARAMETER, "options.values.value": { $ne: option.value } } } },
    { $push: { "parameters.$.options.values": option }, $set: { last_updated_at: new Date() } }
  );
  added += result.modifiedCount;
  print(`  ${option.value}: ${result.modifiedCount === 1 ? "agregada" : "ya estaba"}`);
});
print(`Listo: ${added} serie(s) agregada(s).`);

const updated = db.apis.findOne({ _id: api._id }).parameters.find((parameter) => parameter.name === PARAMETER);
print(`Series permitidas: ${updated.options.values.map((option) => option.value).join(", ")}`);
