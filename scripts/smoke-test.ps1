# End-to-end check on a real Windows machine:
# starts Sweepkit.exe, scans caches and a fake project, cleans the project's node_modules,
# and verifies that a junction inside node_modules did NOT lead to deleting its target.
$ErrorActionPreference = 'Stop'

$root = Join-Path $PWD 'test-tmp'
Remove-Item $root -Recurse -Force -ErrorAction SilentlyContinue
$proj = Join-Path $root 'code\webapp'
$nm = Join-Path $proj 'node_modules\react'
$precious = Join-Path $root 'precious'
New-Item -ItemType Directory -Force $nm, $precious, (Join-Path $proj 'src') | Out-Null
'{}' | Set-Content (Join-Path $proj 'package.json')
'keep me' | Set-Content (Join-Path $proj 'src\main.js')
'precious' | Set-Content (Join-Path $precious 'file.txt')
$big = New-Object byte[] (3MB); (New-Object Random).NextBytes($big)
[IO.File]::WriteAllBytes((Join-Path $nm 'index.js'), $big)
Set-ItemProperty (Join-Path $nm 'index.js') -Name IsReadOnly -Value $true
cmd /c mklink /J "$proj\node_modules\linked" "$precious" | Out-Null

$env:SWEEPKIT_NO_BROWSER = '1'
$out = Join-Path $root 'out.txt'
$proc = Start-Process -FilePath .\Sweepkit.exe -RedirectStandardOutput $out -PassThru -NoNewWindow
try {
  $url = $null
  for ($i = 0; $i -lt 50 -and -not $url; $i++) {
    Start-Sleep -Milliseconds 200
    if (Test-Path $out) { $m = Select-String -Path $out -Pattern 'http://\S+' | Select-Object -First 1; if ($m) { $url = $m.Matches[0].Value } }
  }
  if (-not $url) { throw 'Sweepkit did not print its address' }
  $base = ($url -split '/\?')[0]
  $tok = ($url -split 't=')[1]
  $h = @{ 'X-Token' = $tok }
  function Api($path, $body) {
    if ($null -eq $body) { return Invoke-RestMethod -Uri "$base$path" -Headers $h }
    return Invoke-RestMethod -Uri "$base$path" -Headers $h -Method Post -ContentType 'application/json' -Body ($body | ConvertTo-Json -Compress)
  }
  function WaitJob { for ($i = 0; $i -lt 600; $i++) { $s = Api '/api/state'; if (-not $s.job.running) { return $s }; Start-Sleep -Milliseconds 300 }; throw 'job timed out' }

  # Token is enforced
  try { Invoke-RestMethod -Uri "$base/api/state" | Out-Null; throw 'API answered without a token' } catch { if ($_.Exception.Message -eq 'API answered without a token') { throw } }

  $s = Api '/api/state'
  Write-Host "Drives:"; $s.drives | ForEach-Object { Write-Host ("  {0} {1:N1} GB free of {2:N1} GB" -f $_.path, ($_.free/1GB), ($_.total/1GB)) }
  if (-not $s.drives) { throw 'No drives reported' }

  Api '/api/scan/caches' @{} | Out-Null; $s = WaitJob
  Write-Host "Caches: $($s.job.message)"
  $s.caches | ForEach-Object { Write-Host ("  [{0}] {1} {2:N1} MB" -f $_.group, $_.name, ($_.size/1MB)) }

  Api '/api/scan/projects' @{ path = $root } | Out-Null; $s = WaitJob
  Write-Host "Projects: $($s.job.message)"
  $item = $s.projects | Where-Object { $_.name -eq 'node_modules' }
  if (-not $item) { throw 'node_modules was not found' }
  if ($item.size -lt 3MB -or $item.size -gt 3.1MB) { throw "Unexpected size $($item.size) (junction must not be counted)" }

  Api '/api/scan/disk' @{ path = $root } | Out-Null; $s = WaitJob
  Write-Host "Disk view of test folder: $($s.disk.total) bytes in $($s.disk.entries.Count) entries"

  Api '/api/clean' @{ ids = @($item.id) } | Out-Null; $s = WaitJob
  Write-Host "Clean: $($s.job.message)"
  if (Test-Path "$proj\node_modules") { throw 'node_modules still exists' }
  if (-not (Test-Path "$precious\file.txt")) { throw 'Junction target was deleted!' }
  if (-not (Test-Path "$proj\src\main.js")) { throw 'Source file was deleted!' }
  Write-Host 'Smoke test passed.'
} finally {
  Stop-Process -Id $proc.Id -Force -ErrorAction SilentlyContinue
}
