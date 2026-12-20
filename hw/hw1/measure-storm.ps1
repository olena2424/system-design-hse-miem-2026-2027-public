param([ValidateSet('baseline','batch','replay','locks')][string]$Stage='locks',[string]$Go='go')
& (Join-Path $PSScriptRoot 'measure-friends.ps1') -Stage $Stage -Scenario storm -ResetFixture -Go $Go



