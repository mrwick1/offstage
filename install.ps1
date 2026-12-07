# offstage installer for Windows: user level, no admin rights, no system setting changed.
#
#   & ([scriptblock]::Create((irm https://raw.githubusercontent.com/mrwick1/offstage/main/install.ps1)))
#
# What it does, in order:
#   1. verifies Offstage, the native apps helper and Bare against release.tsv
#      and installs them together in %LOCALAPPDATA%\offstage\bin.
#   2. writes the configuration file with the defaults (an existing file stays).
#   3. registers the MCP server with Claude Code and Codex when found.
#
# Options and environment:
#   -Agents LIST             claude, codex, or none (default: every agent found)
#   -NoBare                  rejected: Bare is required
#   -BinaryOnly              verify or install without registering agents
#   -BareOnly                repair the full payload without config or registration
#   -Uninstall               remove installed executables and MCP registrations; keep saved state
#   -Channel stable|beta     select a channel (default for a new install: beta)
#   OFFSTAGE_VERSION=vX.Y.Z  pin a release
#   OFFSTAGE_BIN_DIR=DIR     where offstage.exe goes (default %LOCALAPPDATA%\offstage\bin)
#   OFFSTAGE_RELEASE_BASE=URL  where the assets are fetched from (tests)
#   OFFSTAGE_BARE_VERSION=vX.Y.Z  pin Bare for a legacy prerelease
#   OFFSTAGE_BARE_RELEASE_BASE=URL  where the bare assets are fetched from (tests)
param([string]$Agents = 'all', [switch]$BinaryOnly, [switch]$Uninstall, [switch]$NoBare, [switch]$BareOnly,
      [ValidateSet('stable', 'beta')][string]$Channel)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$Repo = if ($env:OFFSTAGE_REPO) { $env:OFFSTAGE_REPO } else { 'mrwick1/offstage' }
$Dir = Join-Path $env:LOCALAPPDATA 'offstage'
$BinDir = if ($env:OFFSTAGE_BIN_DIR) { $env:OFFSTAGE_BIN_DIR } else { Join-Path $Dir 'bin' }
$BinDir = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($BinDir)
$Exe = Join-Path $BinDir 'offstage.exe'
$Apps = Join-Path $BinDir 'offstage-apps.exe'
$BareMcp = Join-Path $BinDir 'bare-mcp.exe'
$BareDrive = Join-Path $BinDir 'bare-drive.exe'
$TagPattern = '\Av[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?\z'
$Assets = [ordered]@{
  'bare-mcp.exe' = 'bare-mcp-windows-amd64.exe'
  'bare-drive.exe' = 'bare-drive-windows-amd64.exe'
  'offstage-apps.exe' = 'offstage-apps-windows-amd64.exe'
  'offstage.exe' = 'offstage-windows-amd64.exe'
}
$ManifestName = 'release.tsv'
$InstalledManifest = Join-Path $BinDir $ManifestName

# Messages go to stderr: the plugin's launcher keeps stdout for MCP.
function Say($m) { [Console]::Error.WriteLine("==> $m") }
function Warn($m) { [Console]::Error.WriteLine("warning: $m") }
function Wanted($n) { $a = $Agents -split ','; ($a -contains 'all') -or ($a -contains $n) }
function Have($c) { [bool](Get-Command $c -ErrorAction SilentlyContinue) }

# Run a native command, hide its output, return whether it succeeded.
function Try-Run {
  $ErrorActionPreference = 'Continue'
  & $args[0] $args[1..($args.Count - 1)] *> $null
  $LASTEXITCODE -eq 0
}

# Is release tag $a older than $b? Semver order: v1.0.0-beta.2 < v1.0.0-beta.10 < v1.0.0.
# [version] alone cannot parse a prerelease suffix.
function Test-Older($a, $b) {
  $x = $a.Substring(1) -split '-', 2; $y = $b.Substring(1) -split '-', 2
  if ([version]$x[0] -ne [version]$y[0]) { return [version]$x[0] -lt [version]$y[0] }
  if ($x.Count -ne $y.Count) { return $x.Count -gt $y.Count }
  if ($x.Count -eq 1) { return $false }
  $p = $x[1] -split '\.'; $q = $y[1] -split '\.'
  for ($i = 0; $i -lt [Math]::Min($p.Count, $q.Count); $i++) {
    if ($p[$i] -eq $q[$i]) { continue }
    if ($p[$i] -match '^\d+$' -and $q[$i] -match '^\d+$') { return [long]$p[$i] -lt [long]$q[$i] }
    return $p[$i] -lt $q[$i]
  }
  $p.Count -lt $q.Count
}

function Get-ReleaseManifest($path, $want) {
  $fields = @{}
  $digests = @{}
  foreach ($line in Get-Content -LiteralPath $path) {
    $row = $line -split "`t"
    if ($row[0] -ceq 'asset') {
      if ($row.Count -ne 3 -or $row[1] -cnotmatch '\A[A-Za-z0-9._-]+\z' -or
          $row[2] -cnotmatch '\A[0-9a-f]{64}\z' -or $digests.ContainsKey($row[1])) {
        throw "invalid or duplicate asset row in $ManifestName"
      }
      $digests[$row[1]] = $row[2]
    } else {
      if ($row.Count -ne 2 -or $row[0] -cnotin @('format', 'offstage', 'commit', 'bare') -or
          $fields.ContainsKey($row[0])) { throw "invalid or duplicate metadata in $ManifestName" }
      $fields[$row[0]] = $row[1]
    }
  }
  if ($fields.format -cne '1' -or $fields.offstage -cnotmatch $TagPattern -or
      ($want -and $fields.offstage -cne $want) -or $fields.commit -cnotmatch '\A[0-9a-f]{40}\z' -or
      $fields.bare -cnotmatch '\Av[0-9]+\.[0-9]+\.[0-9]+\z') {
    throw "invalid release metadata in $ManifestName"
  }
  foreach ($asset in $Assets.Values) {
    if (-not $digests.ContainsKey($asset)) { throw "no checksum for $asset in $ManifestName" }
  }
  @{ Tag = $fields.offstage; Bare = $fields.bare; Digests = $digests }
}

function Get-LegacyDigests($path, $assets) {
  $digests = @{}
  foreach ($line in Get-Content -LiteralPath $path) {
    $row = $line.Trim() -split '\s+'
    if ($row.Count -lt 2) { continue }
    $name = $row[1].TrimStart('*')
    if ($name -notin $assets) { continue }
    if ($row.Count -ne 2 -or $row[0] -cnotmatch '\A[0-9a-f]{64}\z' -or $digests.ContainsKey($name)) {
      throw "invalid or duplicate checksum for $name in SHA256SUMS"
    }
    $digests[$name] = $row[0]
  }
  $digests
}

function Get-Asset($url, $path) {
  Invoke-WebRequest -UseBasicParsing -TimeoutSec 120 -Uri $url -OutFile $path
}

function Test-Digest($path, $expected) {
  [IO.File]::Exists($path) -and (Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash -ieq $expected
}

function Publish-Payload($stage, $names) {
  $id = [guid]::NewGuid()
  $saved = @{}
  $moved = @{}
  try {
    foreach ($name in $names) {
      $dest = Join-Path $BinDir $name
      $src = Join-Path $stage $name
      if ([IO.Directory]::Exists($dest)) { throw "$dest is a directory" }
      # A running .exe can be renamed but may stay locked until its process exits.
      if ([IO.File]::Exists($dest)) {
        $old = "$dest.old-$id"
        [IO.File]::Move($dest, $old)
        $saved[$name] = $old
      }
      if ([IO.File]::Exists($src)) {
        [IO.File]::Move($src, $dest)
        $moved[$name] = $true
      }
    }
  } catch {
    [array]::Reverse($names)
    foreach ($name in $names) {
      $dest = Join-Path $BinDir $name
      try {
        if ($moved[$name]) { [IO.File]::Move($dest, (Join-Path $stage $name)) }
        if ($saved[$name]) { [IO.File]::Move($saved[$name], $dest) }
      } catch {
        Warn "could not restore $dest from $($saved[$name]): $($_.Exception.Message)"
      }
    }
    throw
  }
}

function Install-Payload {
  if ($NoBare -or $env:OFFSTAGE_NO_BARE -eq '1') {
    throw 'Bare is required; -NoBare and OFFSTAGE_NO_BARE are no longer supported'
  }
  $pin = $env:OFFSTAGE_VERSION
  $installed = $null
  if ([IO.File]::Exists($InstalledManifest)) {
    try { $installed = Get-ReleaseManifest $InstalledManifest } catch { Warn $_.Exception.Message }
  }
  $selectedChannel = if ($Channel) { $Channel } elseif ($installed -and -not $installed.Tag.Contains('-')) {
    'stable'
  } else { 'beta' }
  $plugin = $null
  if (-not $pin -and $selectedChannel -eq 'beta' -and $PSScriptRoot) {
    $path = Join-Path $PSScriptRoot '.claude-plugin\plugin.json'
    if (Test-Path -LiteralPath $path -PathType Leaf) {
      $tag = 'v' + (Get-Content -LiteralPath $path -Raw | ConvertFrom-Json).version
      if ($tag -cmatch $TagPattern -and $tag.Contains('-')) { $plugin = $tag }
    }
  }
  $want = if ($pin) {
    $pin
  } elseif ($installed -and -not $Channel -and ($BareOnly -or ($BinaryOnly -and $selectedChannel -eq 'stable'))) {
    $installed.Tag
  } elseif ($selectedChannel -eq 'stable') {
    (Invoke-RestMethod -UseBasicParsing -TimeoutSec 30 "https://api.github.com/repos/$Repo/releases/latest").tag_name
  } elseif ($plugin) {
    $plugin
  } else {
    'v' + (Invoke-RestMethod -UseBasicParsing -TimeoutSec 30 "https://raw.githubusercontent.com/$Repo/beta/.claude-plugin/plugin.json").version
  }
  if ($want -cnotmatch $TagPattern) { throw "invalid Windows release tag: $want" }
  if (($Channel -or -not $pin) -and (($selectedChannel -eq 'beta') -ne $want.Contains('-'))) {
    throw "$want is outside the selected channel"
  }

  # Preserve newer releases and source builds on implicit launcher updates.
  if ($BinaryOnly -and -not $pin) {
    if (-not $Channel) {
      if ($installed -and (Test-Older $want $installed.Tag)) {
        $want = $installed.Tag
      } elseif (-not [IO.File]::Exists($InstalledManifest) -and [IO.File]::Exists($Exe)) {
        $have = try { & $Exe version | Select-Object -First 1 } catch {}
        if ($have -and ($have -cnotmatch $TagPattern -or (Test-Older $want $have))) { return }
      }
    }
    if (-not $env:OFFSTAGE_RELEASE_BASE -and $installed -and $installed.Tag -ceq $want) {
      $healthy = $true
      foreach ($name in $Assets.Keys) {
        if (-not (Test-Digest (Join-Path $BinDir $name) $installed.Digests[$Assets[$name]])) { $healthy = $false; break }
      }
      if ($healthy) { return }
    }
  }

  $base = if ($env:OFFSTAGE_RELEASE_BASE) { $env:OFFSTAGE_RELEASE_BASE } else { "https://github.com/$Repo/releases/download/$want" }
  # Stage on the destination volume so file renames do not copy partial files.
  $stage = Join-Path $BinDir ('.offstage-stage-' + [guid]::NewGuid())
  [void][IO.Directory]::CreateDirectory($stage)
  try {
    $manifest = Join-Path $stage $ManifestName
    $legacy = $false
    try {
      Get-Asset "$base/$ManifestName" $manifest
    } catch {
      if ([int]$_.Exception.Response.StatusCode -ne 404 -or ($want -cne $pin -and $want -cne $plugin) -or
          -not $want.Contains('-') -or ($installed -and $installed.Tag -ceq $want)) { throw }
      [IO.File]::Delete($manifest)
      $legacy = $true
    }
    if ($legacy) {
      $bare = if ($env:OFFSTAGE_BARE_VERSION) { $env:OFFSTAGE_BARE_VERSION } else { 'latest' }
      if ($bare -cnotmatch '\A(latest|v[0-9]+\.[0-9]+\.[0-9]+)\z') { throw "invalid legacy Bare tag: $bare" }
    } else {
      $release = Get-ReleaseManifest $manifest $want
      $bare = $release.Bare
      $digests = $release.Digests
    }
    $bareBase = if ($env:OFFSTAGE_BARE_RELEASE_BASE) { $env:OFFSTAGE_BARE_RELEASE_BASE } elseif ($bare -eq 'latest') {
      'https://github.com/mrwick1/bare/releases/latest/download'
    } else { "https://github.com/mrwick1/bare/releases/download/$bare" }

    if ($legacy) {
      Say "installing legacy prerelease $want from SHA256SUMS"
      $sums = Join-Path $stage 'SHA256SUMS'
      Get-Asset "$base/SHA256SUMS" $sums
      $digests = Get-LegacyDigests $sums @($Assets['offstage.exe'], $Assets['offstage-apps.exe'])
      Get-Asset "$bareBase/SHA256SUMS" $sums
      $digests += Get-LegacyDigests $sums @($Assets['bare-mcp.exe'], $Assets['bare-drive.exe'])
    }
    Say "verifying Offstage $want and Bare $bare for windows/amd64"
    $changed = @()
    $verifyExe = $Exe
    foreach ($name in $Assets.Keys) {
      $asset = $Assets[$name]
      if (-not $digests.ContainsKey($asset)) {
        if ($legacy -and $name -eq 'offstage-apps.exe') { $changed += $name; continue }
        throw "no checksum for $asset"
      }
      if (Test-Digest (Join-Path $BinDir $name) $digests[$asset]) { continue }
      $srcBase = if ($name.StartsWith('bare-')) { $bareBase } else { $base }
      $dest = Join-Path $stage $name
      Get-Asset "$srcBase/$asset" $dest
      if (-not (Test-Digest $dest $digests[$asset])) { throw "checksum mismatch for $asset" }
      $changed += $name
      if ($name -eq 'offstage.exe') { $verifyExe = $dest }
    }
    $reported = (& $verifyExe version | Out-String).Trim()
    if ($LASTEXITCODE -ne 0 -or $reported -cne $want) { throw "offstage binary reported '$reported' with exit code $LASTEXITCODE (expected $want)" }

    Publish-Payload $stage ($changed + $ManifestName)
    Say "installed $Exe ($want, Bare $bare)"
  } finally {
    Remove-Item -LiteralPath $stage -Recurse -Force -ErrorAction SilentlyContinue
  }
}

function Open-InstallLock {
  # Use the same lock file as the older in-process beta updater.
  $deadline = [DateTime]::UtcNow.AddSeconds(30)
  do {
    try { return [IO.File]::Open("$Exe.update.lock", 'OpenOrCreate', 'ReadWrite', 'None') }
    catch [IO.IOException] {
      if (($_.Exception.GetBaseException().HResult -band 0xffff) -notin @(32, 33)) { throw }
      if ([DateTime]::UtcNow -ge $deadline) { throw "another offstage installation is in progress in $BinDir" }
      Start-Sleep -Milliseconds 200
    }
  } while ($true)
}

# The configuration file, every key at its default. An existing file is kept.
function Write-Config {
  try { $out = & $Exe config 2>$null; if ($out -match '^wrote') { Say $out } } catch {}
}

# Each agent gets the MCP server with the absolute path, so PATH does not matter.
function Register-Agents {
  if ($Agents -eq 'none') { Say 'no agent registration asked (-Agents none)'; return }
  $found = $false
  if ((Wanted 'claude') -and (Have 'claude')) {
    $found = $true
    if (Try-Run claude mcp get offstage) { Say 'claude: already registered' }
    elseif (Try-Run claude mcp add --scope user offstage -- $Exe mcp) { Say 'claude: MCP server registered' }
    else { Warn "claude: run  claude mcp add --scope user offstage -- $Exe mcp" }
  }
  if ((Wanted 'codex') -and (Have 'codex')) {
    $found = $true
    if (Select-String -Path (Join-Path $HOME '.codex\config.toml') -Pattern '^\[mcp_servers\.offstage\]' -Quiet -ErrorAction SilentlyContinue) { Say 'codex: already registered' }
    elseif (Try-Run codex mcp add offstage -- $Exe mcp) { Say 'codex: MCP server registered' }
    else { Warn "codex: run  codex mcp add offstage -- $Exe mcp" }
  }
  if (-not $found) { Say "no selected agent found; any MCP client can run  $Exe mcp  (see the README)" }
  try { & $Exe agent-rule install } catch { Warn "could not add the beta reporting rule; run  offstage agent-rule install" }
}

function Remove-All {
  Say "removing offstage executables and MCP registrations; saved state stays"
  if (Have 'claude') { [void](Try-Run claude mcp remove --scope user offstage) }
  if (Have 'codex') { [void](Try-Run codex mcp remove offstage) }
  if (Test-Path -LiteralPath $Exe -PathType Leaf) {
    try { & $Exe agent-rule remove } catch {}
    [void](Try-Run $Exe gc --all)
  }
  $files = @($Exe, $Apps, $InstalledManifest)
  if ([IO.File]::Exists($InstalledManifest) -or $BinDir -ieq (Join-Path $Dir 'bin')) {
    $files += @($BareMcp, $BareDrive)
  }
  foreach ($path in $files) {
    if ([IO.File]::Exists($path)) { [IO.File]::Delete($path) }
  }
}

try {
  [void][IO.Directory]::CreateDirectory($BinDir)
  $lock = Open-InstallLock
  try {
    if ($Uninstall) { Remove-All; return }
    Install-Payload
    foreach ($name in @($Assets.Keys) + $ManifestName) {
      Get-ChildItem -LiteralPath $BinDir -Filter "$name.old-*" -File -ErrorAction SilentlyContinue |
        Remove-Item -Force -ErrorAction SilentlyContinue
    }
    if (-not $BareOnly) {
      Write-Config
      if (-not $BinaryOnly) { Register-Agents }
    }
  } finally {
    $lock.Dispose()
  }
} catch {
  [Console]::Error.WriteLine("error: $($_.Exception.Message)")
  exit 1
}
