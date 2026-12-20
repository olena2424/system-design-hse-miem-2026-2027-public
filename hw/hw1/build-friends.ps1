param([ValidateSet('baseline','geometry','batch','replay','locks')][string]$Stage='locks')
$ErrorActionPreference='Stop'
$callerLocation=(Get-Location).Path
$root=[IO.Path]::GetFullPath((Join-Path $PSScriptRoot '../..'))
Set-Location (Join-Path $root 'soldout')
$mapping=@{ 'internal/catalog/app/group.go'='catalog-group.go.txt'; 'internal/booking/app/group.go'='booking-group.go.txt'; 'internal/booking/app/service.go'='service.go.txt' }
$original=@{}
$dest=Join-Path $PSScriptRoot "artifacts/friends-$Stage"
New-Item -ItemType Directory $dest -Force | Out-Null
try {
 foreach($file in $mapping.Keys){$original[$file]=[IO.File]::ReadAllBytes((Join-Path (Get-Location) $file));Copy-Item (Join-Path $PSScriptRoot "variants/$Stage/$($mapping[$file])") $file -Force}
 & docker build --build-arg VERSION=hw1-l5-$Stage -t soldout-hw1-l5:$Stage . *> "$dest/build.txt"
 if($LASTEXITCODE -ne 0){throw "Сборка $Stage завершилась с ошибкой"}
 @{revision=(git rev-parse HEAD);lesson5=(git rev-parse lesson-5);stage=$Stage;image=(& docker image inspect --format '{{.Id}}' soldout-hw1-l5:$Stage);sourceHashes=@(Get-FileHash internal/booking/app/service.go,internal/catalog/app/group.go,internal/booking/app/group.go,internal/booking/adapters/pg/group.go -Algorithm SHA256 | Select-Object Path,Hash)} | ConvertTo-Json -Depth 5 | Set-Content "$dest/build-metadata.json"
} finally {foreach($file in $original.Keys){[IO.File]::WriteAllBytes((Join-Path (Get-Location) $file),$original[$file])};Set-Location $callerLocation}





