const fs=require('fs'); const path=require('path');
const root=__dirname;
const phases=['baseline','geometry','batch','replay','locks'];
const label={baseline:'Baseline',geometry:'Кэш геометрии',batch:'Пакетная вставка',replay:'Быстрый повтор (отклонён)',locks:'Пакетные блокировки (финал)'};
const f=x=>Number(x).toFixed(2), percent=x=>f(x*100)+'%';
const dir=p=>path.join(root,'artifacts','friends-'+p);
const read=(p,file)=>JSON.parse(fs.readFileSync(path.join(dir(p),file),'utf8'));
const data=phases.map(p=>({p,m:read(p,'summary.json').metrics,meta:read(p,'metadata.json')}));
for(const d of data){if(d.meta.lesson5!==d.meta.revision || d.meta.revision!=='4a150509941bfb34d7fd889b04394d4fbca01a0b')throw Error('Неверная база '+d.p);if(d.meta.profileExit!==0 || d.meta.traceError)throw Error('Неполные артефакты '+d.p);}
const trend=(m,name)=>['p(50)','p(95)','p(99)'].map(k=>f(m[`http_req_duration{name:${name}}`][k])).join(' / ');
let lines=['## 4. Результаты измерений','', 'Все задержки — мс. Вход: 20 итераций/с, 90 с, count=4. Group включает ответы 201 и 409. Полный путь содержит повтор ключа. Номера коммитов, интервалы и image ID — в metadata.json каждого прогона.','',
'| Версия | HTTP RPS | 5xx/сеть | Group p50 / p95 / p99 | Pay p50 / p95 / p99 | Успешные группы | I1–I7 | k6 exit |',
'|---|---:|---:|---|---|---:|---|---:|'];
for(const {p,m,meta} of data)lines.push(`| ${label[p]} | ${f(m.http_reqs.rate)} | ${percent(m.server_errors.value)} | ${trend(m,'group')} | ${trend(m,'pay')} | ${percent(m.group_success.value)} | ${meta.invariantExit===0?'0 нарушений':'есть нарушения'} | ${meta.k6Exit} |`);
lines.push('', '| Версия | Order p50 / p95 / p99 | Tickets p50 / p95 / p99 | Group p99 только 201 | Потерянные итерации |', '|---|---|---|---:|---:|');
for(const {p,m} of data)lines.push(`| ${label[p]} | ${trend(m,'order')} | ${trend(m,'tickets')} | ${f(m['http_req_duration{name:group,expected_response:true}']['p(99)'])} | ${m.dropped_iterations.count} |`);
lines.push('', 'Источники: '+phases.map(p=>`[${p}](artifacts/friends-${p}/summary.json)`).join(', ')+'.', '', '### SQL top-5 и CPU', '', '| Версия | Top-5 по total_exec_time, с | Сумма top-5, с | CPU samples за 60 с |', '|---|---|---:|---:|');
for(const {p} of data){const text=fs.readFileSync(path.join(dir(p),'pg-top.txt'),'utf8');const rows=[...text.matchAll(/^\s*(\d+)\s*\|\s*([\d.]+).*?\/\*\s*([\w.]+)/gm)].slice(0,5);const cpu=fs.readFileSync(path.join(dir(p),'pprof-top.txt'),'utf8').match(/Total samples = ([\d.]+)s/);lines.push(`| ${label[p]} | ${rows.map(r=>r[3]+' '+f(Number(r[2])/1000)).join('; ')} | ${f(rows.reduce((s,r)=>s+Number(r[2])/1000,0))} | ${cpu?cpu[1]:'см. профиль'} с |`);}
lines.push('', 'Полные SQL: `pg-top.txt`; отдельные счётчики чтения геометрии и вставок: `pg-targets.txt`. Суммы SQL — накопленные времена, включая ожидания и асинхронную проекцию; их нельзя складывать с HTTP latency или считать CPU БД.', '', '### Контроль обычного hold: стандартный storm', '');
const controls=['baseline','locks'];
if(controls.every(p=>fs.existsSync(path.join(dir('storm-'+p),'metadata.json')))){
lines.push('| Версия | HTTP RPS | HTTP-ошибки | p99 hold, мс | Инварианты | k6 exit |','|---|---:|---:|---:|---|---:|');
for(const p of controls){const m=read('storm-'+p,'summary.json').metrics, meta=read('storm-'+p,'metadata.json');lines.push(`| ${p==='baseline'?'Baseline':'Финал locks'} | ${f(m.http_reqs.rate)} | ${percent(m.http_req_failed.value)} | ${f(m['http_req_duration{name:hold}']['p(99)'])} | ${meta.invariantExit===0?'зелёные':'см. invariants.txt'} | ${meta.k6Exit} |`);}
lines.push('', 'Ошибки в этой таблице — `http_req_failed` исходного storm, а не отдельный Rate 5xx. При ненулевых 5xx хвосты не интерпретируются как доказательство успеха. Источники: [baseline](artifacts/friends-storm-baseline/summary.json), [финал](artifacts/friends-storm-locks/summary.json).');
}else lines.push('Контрольные прогоны ещё не завершены.');
if(fs.existsSync(path.join(dir('final'),'metadata.json'))){
 const m=read('final','summary.json').metrics,meta=read('final','metadata.json');
 lines.push('', '### Итоговый повтор locks: все шаги', '', 'Поток и лимиты прежние: 20 итераций/с, 90 с, count=4. Дополнительно экспортированы гистограммы очереди и повтора ключа. Это отдельный повтор, а не замена точки locks в сравнительной серии.', '', '| Шаг | p50 / p95 / p99, мс |','|---|---|');
 for(const n of ['queue_join','group','group_replay','order','pay','tickets'])lines.push(`| ${n} | ${trend(m,n)} |`);
 lines.push('', `k6 exit=${meta.k6Exit}; 5xx/сеть=${percent(m.server_errors.value)}; успешных групп=${percent(m.group_success.value)}; потерянных итераций=${m.dropped_iterations.count}; invariant-checker exit=${meta.invariantExit}.`, '', '[Полная сводка](artifacts/friends-final/summary.json), [инварианты](artifacts/friends-final/invariants.txt), [metadata](artifacts/friends-final/metadata.json). Все результаты показаны раздельно; лучший p99 из повторов не выбирается вместо остальных.');
}
fs.writeFileSync(path.join(root,'RESULTS.md'),lines.join('\n')+'\n');
console.log('RESULTS.md сформирован из JSON измерений на lesson-5');
