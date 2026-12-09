#requires -Version 7.0
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$RuntimeSource,
    [Parameter(Mandatory)][string]$OutputRoot,
    [string]$Version = '0.2.5-custom.1',
    [string]$Go = 'go',
    [string]$DotNet = 'dotnet',
    [string]$Node = 'node',
    [string]$Npm = 'npm.cmd',
    [string]$Uv = 'uv',
    [string]$GoModuleCache,
    [string]$GoBuildCache,
    [string]$MihomoPath,
    [string]$MihomoSha256,
    [switch]$PrepareOnly,
    [switch]$SkipUI,
    [switch]$Zip
)
$ErrorActionPreference = 'Stop'
$repository = Split-Path $PSScriptRoot -Parent
$runtime = (Resolve-Path -LiteralPath $RuntimeSource).Path.TrimEnd('\', '/')
$output = [IO.Path]::GetFullPath($OutputRoot).TrimEnd('\', '/')
if ($output -eq $runtime -or $output.StartsWith($runtime + '\', [StringComparison]::OrdinalIgnoreCase)) {
    throw 'Choose an output root separate from the official runtime source.'
}
if ($Version -cnotmatch '^0\.2\.5-custom\.[1-9][0-9]*$') { throw 'Custom version must be 0.2.5-custom.N.' }
$manifestPath = Join-Path $runtime 'Cage.install-files.json'
$manifestHash = '0BE98B012F5F4C7BBC25494D5BF94643373E737A1FDD75947E360F62B05DA86E'
if ((Get-FileHash -LiteralPath $manifestPath -Algorithm SHA256).Hash -ne $manifestHash) {
    throw 'Runtime source is not the pinned Claude-Cage v0.2.5 Windows repair release.'
}
$tools = @{}
foreach ($entry in @{ go=$Go; dotnet=$DotNet; node=$Node; npm=$Npm; uv=$Uv }.GetEnumerator()) {
    $tools[$entry.Key] = (Get-Command $entry.Value -ErrorAction Stop).Source
}
$saved = @{}
foreach ($name in @('PATH','GOOS','GOARCH','CGO_ENABLED','GOMODCACHE','GOCACHE','DOTNET_ROOT')) {
    $saved[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
}
function Invoke-Checked([string]$Executable, [string[]]$Arguments) {
    & $Executable @Arguments
    if ($LASTEXITCODE -ne 0) { throw "$([IO.Path]::GetFileName($Executable)) failed with exit code $LASTEXITCODE." }
}
function Compress-BuildFile([string]$Source, [string]$Target) {
    $temporary = $Target + '.' + [Guid]::NewGuid().ToString('N') + '.tmp'
    $input = [IO.File]::OpenRead($Source)
    try {
        $outputStream = [IO.File]::Create($temporary)
        try {
            $gzip = [IO.Compression.GZipStream]::new($outputStream, [IO.Compression.CompressionLevel]::SmallestSize, $true)
            try { $input.CopyTo($gzip) } finally { $gzip.Dispose() }
        } finally { $outputStream.Dispose() }
        [IO.File]::Move($temporary, $Target, $true)
    } finally {
        $input.Dispose()
        if ([IO.File]::Exists($temporary)) { [IO.File]::Delete($temporary) }
    }
}
Push-Location $repository
try {
    $env:PATH = (($tools.Values | ForEach-Object { Split-Path $_ -Parent } | Select-Object -Unique) -join ';') + ';' + $env:PATH
    $env:DOTNET_ROOT = Split-Path $tools.dotnet -Parent
    if ($GoModuleCache) { $env:GOMODCACHE = [IO.Path]::GetFullPath($GoModuleCache) }
    if ($GoBuildCache) { $env:GOCACHE = [IO.Path]::GetFullPath($GoBuildCache) }
    $requiredSdk = (Get-Content -LiteralPath 'global.json' -Raw | ConvertFrom-Json).sdk.version
    if ((& $tools.dotnet --version) -ne $requiredSdk) { throw "Expected .NET SDK $requiredSdk." }
    Invoke-Checked $tools.go @('version')
    Invoke-Checked $tools.node @('--version')
    Invoke-Checked $tools.uv @('--version')
    & (Join-Path $PSScriptRoot 'link-windows.ps1')
    if (-not $?) { throw 'Windows source link preparation failed.' }
    $prepared = Join-Path $repository '_output/custom-prepared'
    New-Item -ItemType Directory -Force -Path $prepared | Out-Null
    $lockHash = (Get-FileHash -LiteralPath 'ui/package-lock.json').Hash
    $lockRecord = Join-Path $prepared 'npm-lock.sha256'
    if (-not (Test-Path -LiteralPath 'ui/node_modules/.package-lock.json') -or
        -not (Test-Path -LiteralPath $lockRecord) -or (Get-Content -LiteralPath $lockRecord -Raw).Trim() -ne $lockHash) {
        Invoke-Checked $tools.npm @('--prefix', 'ui', 'ci', '--no-audit', '--no-fund')
        [IO.File]::WriteAllText($lockRecord, $lockHash)
    }
    $limaVersion = (Get-Content -LiteralPath 'internal/limaembed/lima-version' -Raw).Trim()
    $env:GOOS = 'linux'; $env:GOARCH = 'amd64'; $env:CGO_ENABLED = '0'
    $guest = Join-Path $prepared 'lima-guestagent.Linux-x86_64'
    Invoke-Checked $tools.go @('build', '-trimpath', '-ldflags', "-s -w -X github.com/lima-vm/lima/v2/pkg/version.Version=$limaVersion", '-o', $guest, 'github.com/lima-vm/lima/v2/cmd/lima-guestagent')
    Compress-BuildFile $guest (Join-Path $repository 'internal/limaembed/assets/lima-guestagent.Linux-x86_64.gz')
    New-Item -ItemType Directory -Force -Path 'internal/limaembed/assets/templates' | Out-Null
    Copy-Item 'third_party/lima/templates/*' 'internal/limaembed/assets/templates' -Recurse -Force
    foreach ($architecture in @('amd64', 'arm64')) {
        $env:GOARCH = $architecture
        $tailnet = Join-Path $prepared "cage-tailnet-linux-$architecture"
        Push-Location 'tools/tailnet'
        try { Invoke-Checked $tools.go @('build', '-trimpath', '-ldflags', '-s -w', '-o', $tailnet, '.') }
        finally { Pop-Location }
        Compress-BuildFile $tailnet (Join-Path $repository "internal/tailnetassets/assets/cage-tailnet-linux-$architecture.gz")
    }
    if ($PrepareOnly) { Write-Output "Prepared dependencies and guest assets: $prepared"; return }
    if ($SkipUI) { Invoke-Checked $tools.node @('ui/scripts/verify-build.mjs') }
    else { Invoke-Checked $tools.npm @('run', '--prefix', 'ui', 'build') }
    Invoke-Checked $tools.node @('scripts/check-native-actions.mjs')
    $build = Join-Path $output ("Claude-Cage-$Version-win-x64-" + [Guid]::NewGuid().ToString('N').Substring(0,8))
    $app = Join-Path $build 'Claude-Cage'
    New-Item -ItemType Directory -Force -Path $app | Out-Null
    Invoke-Checked $tools.dotnet @('publish', 'desktop/windows/Cage.Windows.csproj', '-c', 'Release', '-r', 'win-x64', '--self-contained', 'true', '-p:EnableWindowsTargeting=true', '-p:PublishSingleFile=true', '-p:RestoreLockedMode=true', "-p:Version=$Version", "-p:InformationalVersion=$Version", '-p:DebugType=None', '-p:DebugSymbols=false', '-o', $app)
    $resources = @((Get-Content -LiteralPath $manifestPath -Raw | ConvertFrom-Json).files | Where-Object { $_.path -match '^resources[\\/]' })
    foreach ($asset in $resources) {
        $relative = $asset.path.Replace('/', '\')
        $source = [IO.Path]::GetFullPath((Join-Path $runtime $relative))
        $target = [IO.Path]::GetFullPath((Join-Path $app $relative))
        if (-not $source.StartsWith($runtime + '\resources\', [StringComparison]::OrdinalIgnoreCase) -or
            -not $target.StartsWith($app + '\resources\', [StringComparison]::OrdinalIgnoreCase)) { throw 'Runtime manifest path escaped resources.' }
        if ((Get-FileHash -LiteralPath $source -Algorithm SHA256).Hash -ne $asset.sha256) { throw "Official runtime hash mismatch: $relative" }
        New-Item -ItemType Directory -Force -Path (Split-Path $target -Parent) | Out-Null
        Copy-Item -LiteralPath $source -Destination $target
        if ((Get-FileHash -LiteralPath $target -Algorithm SHA256).Hash -ne $asset.sha256) { throw "Copied runtime hash mismatch: $relative" }
    }
    $env:GOOS = 'windows'; $env:GOARCH = 'amd64'
    $tags = 'external_hcs,external_wsl2,yq_noxml,yq_nolua,yq_noini,yq_nohcl,yq_notoml,yq_noprops,yq_nocsv,yq_nouri,yq_nobase64,yq_nosh,yq_noshell'
    $ldflags = "-s -w -X github.com/Lee-xeo/Claude-Cage/internal/version.Version=$Version -X github.com/lima-vm/lima/v2/pkg/version.Version=$limaVersion"
    $backend = Join-Path $app 'resources/cage.exe'
    Invoke-Checked $tools.go @('build', '-trimpath', '-tags', $tags, '-ldflags', $ldflags, '-o', $backend, './cmd/cage')
    if ($MihomoPath) {
        if (-not (Test-Path -LiteralPath $MihomoPath -PathType Leaf)) { throw 'Custom Mihomo file not found.' }
        if ($MihomoSha256 -notmatch '^[a-fA-F0-9]{64}$' -or
            (Get-FileHash -LiteralPath $MihomoPath -Algorithm SHA256).Hash -ne $MihomoSha256) {
            throw 'Specify the reviewed custom Mihomo SHA-256 with -MihomoSha256.'
        }
        Copy-Item -LiteralPath $MihomoPath -Destination (Join-Path $app 'resources/mihomo.exe') -Force
        $coreNotice = "Custom Mihomo v1.19.34-cage-studio-ssh.1, separate executable.`r`nLicense: GPL-3.0; the existing LICENSE text is retained.`r`nSSH connection implementation port reference: https://github.com/Xuxintttt/duskrain-networkfix/commit/e34a4768d1331a35f7c89c069e3d891ee17c3dcf`r`nThis executable differs from the original upstream runtime manifest. See CUSTOM-BUILD.json for its SHA-256 and the accompanying source/patch delivery for corresponding source.`r`n"
        [IO.File]::WriteAllText((Join-Path $app 'resources/licenses/mihomo/NOTICE'), $coreNotice)
    }
    [IO.File]::WriteAllText((Join-Path $app 'resources/custom-profile'), "Claude-Cage custom portable profile; do not remove.\n")
    Invoke-Checked $backend @('verify-vm-assets')
    Invoke-Checked $backend @('verify-web-assets')
    foreach ($file in @('LICENSE','NOTICE','THIRD_PARTY_LICENSES')) { Copy-Item -LiteralPath $file -Destination $app }
    Copy-Item -LiteralPath $manifestPath -Destination (Join-Path $app 'UPSTREAM-RUNTIME-MANIFEST.json')
    $commit = (& git -C $repository rev-parse HEAD).Trim()
    $derived = [ordered]@{
        product = 'Claude-Cage'; version = $Version; upstreamCommit = '181d28f9d50aeb692653c4a4c67e42e30eb6b280'
        sourceCommit = $commit; sourceModified = [bool](& git -C $repository status --porcelain)
        upstreamRuntimeManifestSha256 = $manifestHash.ToLowerInvariant()
        customMihomo = [bool]$MihomoPath; cloudDeploymentKit = 'Unmodified upstream v0.2.5'
        files = @('Cage.exe','resources/cage.exe','resources/mihomo.exe','resources/custom-profile','resources/licenses/mihomo/NOTICE') | ForEach-Object { @{ path=$_; sha256=(Get-FileHash -LiteralPath (Join-Path $app $_)).Hash.ToLowerInvariant() } }
    }
    $derived | ConvertTo-Json -Depth 6 | Set-Content -LiteralPath (Join-Path $app 'CUSTOM-BUILD.json') -Encoding utf8
    [IO.File]::WriteAllText((Join-Path $app 'version.txt'), $Version)
    $readme = @"
Claude-Cage $Version · Windows x64 定制便携版

双击 Cage.exe 打开。请保留完整文件夹；不需要安装或覆盖旧版。
本版默认使用软件目录的 Profile 文件夹，不自动读取或迁移旧版的节点、账号与虚拟机。
首次使用仍需导入自己的代理节点，并按工作台引导初始化 guest。工作台启动自检不代表真实 VM、代理出口或网站 SSH 已通过验收。
网站 SSH 只生成并填入命令，仍需你在终端按 Enter；服务器主机指纹必须事先核对并保存在 Windows known_hosts。

定制版的上游应用自动更新已关闭。更换版本请保留和备份自己的 Profile 及明确选择的环境存储目录。
resources/custom-profile 是隔离资料标记，请勿删除。显式 CLAUDE_CAGE_CONFIG 可覆盖默认位置，供独立验收等用途。
CUSTOM-BUILD.json 记录定制程序哈希。UPSTREAM-RUNTIME-MANIFEST.json 记录官方原始资源来源，不代表修改后的 cage.exe 或 Mihomo 仍与官方文件相同。
随附云部署 tar 仍为官方 v0.2.5，本次本地补丁未重新打入云部署包。
本地构建未做 Windows Authenticode 开发者签名。
"@
    [IO.File]::WriteAllText((Join-Path $app 'README-CUSTOM.txt'), $readme)
    if ($Zip) {
        $archive = "$app-$Version-win-x64.zip"
        [IO.Compression.ZipFile]::CreateFromDirectory($app, $archive, [IO.Compression.CompressionLevel]::Optimal, $true)
        Write-Output "Archive: $archive"
    }
    Write-Output "App: $app"
} finally {
    Pop-Location
    foreach ($name in $saved.Keys) { [Environment]::SetEnvironmentVariable($name, $saved[$name], 'Process') }
}
