// Quita el campo signal_tags de los datasets de backtest (backtest_datasets). Ya no se usa: las señales de cada trigger
// salen de ejecutar su pine_code sobre las velas del CSV (tools/pine_runner), no de columnas CTRD_SIGNAL_<tag>.
// Ejecutarlo una vez por ambiente despues del deploy. Se puede repetir: sin datasets con el campo no hace nada.
//
// Por defecto solo muestra lo que haria (dry run). Con CTRD_APPLY=1 aplica los cambios.
//
// PowerShell:
//   mongosh "mongodb://<user>:<password>@localhost:27018/ctrd_prod?authSource=admin&directConnection=true" --file scripts/unset_backtest_signal_tags.js
//   $env:CTRD_APPLY = "1"; mongosh "..." --file scripts/unset_backtest_signal_tags.js; Remove-Item Env:CTRD_APPLY

const apply = process.env.CTRD_APPLY === "1";
const filter = { signal_tags: { $exists: true } };

const datasets = db.backtest_datasets.find(filter, { tag_asset: 1, tag_candlestick_timeframe: 1, signal_tags: 1 }).toArray();
print(`${datasets.length} dataset(s) con signal_tags`);
datasets.forEach((dataset) => print(`  ${dataset._id} ${dataset.tag_asset} ${dataset.tag_candlestick_timeframe} signal_tags=${JSON.stringify(dataset.signal_tags)}`));

if (!apply) {
  print("Dry run: no se cambio nada. Ejecute con CTRD_APPLY=1 para aplicar.");
  quit(0);
}

const result = db.backtest_datasets.updateMany(filter, { $unset: { signal_tags: "" }, $set: { last_updated_at: new Date() } });
print(`Listo: signal_tags quitado de ${result.modifiedCount} dataset(s)`);
