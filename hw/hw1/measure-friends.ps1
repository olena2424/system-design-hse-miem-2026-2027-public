param(
 [ValidateSet('baseline','geometry','batch','replay','locks')][string]$Stage='locks',
 [ValidateSet('group','storm')][string]$Scenario='group',
 [switch]$ResetFixture,
 [string]$Go='go',
 [int]$Rate=20,
 [string]$Duration='90s',
 [string]$Label=''
)
$ErrorActionPreference='Stop'
Set-Location (Join-Path $PSScriptRoot '../../soldout')
$env:SEED_SEATS_PER_EVENT='40000';$env:HW1_STAGE=$Stage
$name=if($Label){$Label}elseif($Scenario -eq 'storm'){"friends-storm-$Stage"}else{"friends-$Stage"}
if($name -notmatch '^[a-z0-9-]+$'){throw 'Недопустимое имя каталога'}
$dir=[IO.Path]::GetFullPath((Join-Path $PSScriptRoot "artifacts/$name"))
New-Item -ItemType Directory $dir -Force | Out-Null
$c=@('compose','-p','soldout-hw1-l5','-f','docker-compose.yml','-f','compose/lesson-02.yml','-f','compose/lesson-04.yml','-f','compose/lite.yml','-f','compose/hw1.yml')
function Compose { & docker @c @args; if($LASTEXITCODE -ne 0){throw "docker exit=$LASTEXITCODE"} }
Compose stop alloy | Out-Null
if($ResetFixture){
 # Очистка тестовых данных проекта soldout-hw1-l5.
 Compose stop soldout notifier | Out-Null
 Compose exec -T postgres psql -U soldout -d soldout -v ON_ERROR_STOP=1 -c 'TRUNCATE holds, orders, order_items, payments, tickets, notifications, booking_groups, outbox, notifier.processed_events, admissions, catalog_seat_state, catalog_sector_version RESTART IDENTITY;' | Out-Null
 Compose exec -T valkey valkey-cli FLUSHDB | Out-Null
 Compose up -d --no-deps --wait soldout notifier | Out-Null
}
Compose config > "$dir/compose-config.yml"
Compose exec -T postgres psql -U soldout -d soldout -c 'SELECT pg_stat_statements_reset();' | Out-Null
$scenarioFile=if($Scenario -eq 'group'){'k6/friends.js'}else{'k6/storm.js'}
Copy-Item $scenarioFile "$dir/scenario.js" -Force
Copy-Item k6/lib.js "$dir/scenario-lib.js" -Force
$scenarioHash=(Get-FileHash "$dir/scenario.js" -Algorithm SHA256).Hash
$start=[DateTimeOffset]::UtcNow
$cpuProfileProcess=Start-Process -FilePath curl.exe -ArgumentList @('-fsS','--max-time','90','-o',"$dir/cpu.pb.gz",'http://localhost:8080/debug/pprof/profile?seconds=60') -WindowStyle Hidden -PassThru -RedirectStandardError "$dir/pprof-stderr.txt"
$script=if($Scenario -eq 'group'){'/scripts/friends.js'}else{'/scripts/storm.js'}
$extra=@()
if($Scenario -eq 'group'){$extra=@('-e','GROUP_COUNT=4','-e',"RATE=$Rate",'-e',"DURATION=$Duration")}
& docker @c --profile load run --rm --no-deps -e SEATS_PER_EVENT=40000 k6 run @extra --summary-export /results/$name.json $script *> "$dir/k6.txt"
$loadExit=$LASTEXITCODE;$end=[DateTimeOffset]::UtcNow
$cpuProfileProcess.WaitForExit();$cpuProfileProcess.Refresh();$cpuProfileProcessExit=$cpuProfileProcess.ExitCode
if(Test-Path "$dir/cpu.pb.gz"){& $Go tool pprof -top -nodecount=40 "$dir/cpu.pb.gz" *> "$dir/pprof-top.txt"}
Copy-Item "k6/results/$name.json" "$dir/summary.json"
Compose exec -T postgres psql -U soldout -d soldout -c "SELECT calls,round(total_exec_time::numeric,2) total_ms,round(mean_exec_time::numeric,3) mean_ms,rows,query FROM pg_stat_statements WHERE query NOT LIKE '%pg_stat_statements%' ORDER BY total_exec_time DESC LIMIT 10;" > "$dir/pg-top.txt"
Compose exec -T postgres psql -U soldout -d soldout -c "SELECT queryid,calls,round(total_exec_time::numeric,3) total_ms,rows,query FROM pg_stat_statements WHERE query LIKE '%catalog.seats_by_sector%' OR query LIKE '%booking.insert_hold%' OR query LIKE '%booking.insert_group_holds%' OR query LIKE '%booking.lock_seat%' OR query LIKE '%booking.lock_group_seats%' ORDER BY query;" > "$dir/pg-targets.txt"
Compose exec -T postgres psql -U soldout -d soldout -c 'SELECT state,wait_event_type,wait_event,count(*) FROM pg_stat_activity GROUP BY 1,2,3;' > "$dir/pg-activity.txt"
& docker stats --no-stream > "$dir/docker-stats.txt"
$settled=$false
for($attempt=0;$attempt -lt 120;$attempt++){
 $lines=(Invoke-WebRequest -TimeoutSec 10 http://localhost:8080/metrics).Content -split "`n" | Where-Object {$_ -match '^eventbus_queue_depth'}
 if($lines -and ($lines | Where-Object {[double](($_ -split ' ')[-1]) -gt 0}).Count -eq 0){$settled=$true;break};Start-Sleep 1
}
$lines | Set-Content "$dir/queue-depth.txt"
& docker @c exec -T soldout /invariant-checker -i5 > "$dir/invariants.txt";$invariantExit=$LASTEXITCODE
& docker @c logs --no-log-prefix --since $start.ToString('o') --until $end.ToString('o') soldout > "$dir/soldout.log"
# Сохраняем полный лог окна сжато и отдельно короткие образцы ошибок.
$log=[IO.File]::ReadAllBytes("$dir/soldout.log")
$out=[IO.File]::Create("$dir/soldout.log.gz");$gzip=[IO.Compression.GZipStream]::new($out,[IO.Compression.CompressionLevel]::Optimal)
try{$gzip.Write($log,0,$log.Length)}finally{$gzip.Dispose();$out.Dispose()}
$logLines=[Text.Encoding]::UTF8.GetString($log) -split "`n"
$logLines | Where-Object {$_ -match 'пул занят|dropped|deadline exceeded'} | Select-Object -First 20 | Set-Content "$dir/error-samples.txt"
$logLines | Select-Object -Last 200 | Set-Content "$dir/soldout.log"
$traceError=$null
if($Scenario -eq 'group'){
 try{
  Start-Sleep 2
  $q=[uri]::EscapeDataString('{ name = "POST /v1/holds/group" }')
  $search=Invoke-RestMethod -TimeoutSec 20 "http://localhost:3200/api/search?q=$q&start=$($start.ToUnixTimeSeconds())&end=$($end.ToUnixTimeSeconds()+1)&limit=1000"
  $search | ConvertTo-Json -Depth 60 | Set-Content "$dir/traces-search.json"
  $slow=$search.traces | Sort-Object durationMs -Descending | Select-Object -First 1
  if(!$slow){throw 'Tempo не вернул трейс группы'}
  Invoke-WebRequest -TimeoutSec 20 "http://localhost:3200/api/v2/traces/$($slow.traceID)" -OutFile "$dir/trace-slowest.json"
 }catch{$traceError=$_.Exception.Message;$traceError | Set-Content "$dir/trace-error.txt"}
}
@{scenarioHash=$scenarioHash;revision=(git rev-parse HEAD);lesson5=(git rev-parse lesson-5);branch=(git branch --show-current);stage=$Stage;scenario=$Scenario;rate=if($Scenario -eq 'group'){$Rate}else{$null};duration=if($Scenario -eq 'group'){$Duration}else{'2m + 10s ramp-up/down'};groupCount=if($Scenario -eq 'group'){4}else{$null};start=$start.ToString('o');end=$end.ToString('o');wallSeconds=($end-$start).TotalSeconds;k6Exit=$loadExit;profileExit=$cpuProfileProcessExit;invariantExit=$invariantExit;queueSettled=$settled;traceError=$traceError;image=(& docker image inspect --format '{{.Id}}' soldout-hw1-l5:$Stage)} | ConvertTo-Json -Depth 5 | Set-Content "$dir/metadata.json"
Write-Output "$name : k6=$loadExit, invariants=$invariantExit, profile=$cpuProfileProcessExit, queue=$settled"
