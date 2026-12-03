# 签到中心 构建脚本（可移植版）
# 依赖：go 1.21+、fnpack、python3（三者需在 PATH，或通过环境变量指定）
#
#   powershell -File build.ps1                # 按当前版本打包
#   powershell -File build.ps1 -Version 1.1.1 # 同时升版本号（写回 src/main.go 与 package/manifest）
#
param([string]$Version = "")

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $MyInvocation.MyCommand.Path
$srcDir = Join-Path $root 'src'
$pkg = Join-Path $root 'package'
$dist = Join-Path $root 'dist'

$go = if ($env:GO_BIN) { $env:GO_BIN } else { 'go' }
$fnpack = if ($env:FNPACK_BIN) { $env:FNPACK_BIN } else { 'fnpack' }
$python = if ($env:PYTHON_BIN) { $env:PYTHON_BIN } else { 'python' }

New-Item -ItemType Directory -Force -Path $dist | Out-Null
New-Item -ItemType Directory -Force -Path (Join-Path $pkg 'app') | Out-Null

if ($Version) {
    Write-Host "[0/5] 版本号 -> $Version"
    $mainGo = Join-Path $srcDir 'main.go'
    $text = [IO.File]::ReadAllText($mainGo)
    $text = [regex]::Replace($text, '(const appVersion = ")[^"]*(")', "`${1}$Version`${2}")
    [IO.File]::WriteAllText($mainGo, $text)

    $manifest = Join-Path $pkg 'manifest'
    $lines = [IO.File]::ReadAllLines($manifest)
    for ($i = 0; $i -lt $lines.Count; $i++) {
        if ($lines[$i] -match '^version\s*=') { $lines[$i] = "version               = $Version" }
    }
    [IO.File]::WriteAllLines($manifest, $lines)
}

Write-Host '[1/5] 编译 Linux amd64 / arm64 ...'
Push-Location $srcDir
$env:CGO_ENABLED = '0'
$env:GOOS = 'linux'
$env:GOARCH = 'amd64'
& $go build -trimpath -ldflags '-s -w' -o (Join-Path $dist 'signcenter-amd64') .
$env:GOARCH = 'arm64'
& $go build -trimpath -ldflags '-s -w' -o (Join-Path $dist 'signcenter-arm64') .
Pop-Location

Write-Host '[2/5] 复制二进制到 package/app ...'
Copy-Item (Join-Path $dist 'signcenter-amd64') (Join-Path $pkg 'app\signcenter-amd64') -Force
Copy-Item (Join-Path $dist 'signcenter-arm64') (Join-Path $pkg 'app\signcenter-arm64') -Force

Write-Host '[3/5] 生命周期脚本转 LF ...'
Get-ChildItem (Join-Path $pkg 'cmd') -File | ForEach-Object {
    $c = [IO.File]::ReadAllText($_.FullName) -replace "`r`n", "`n"
    [IO.File]::WriteAllText($_.FullName, $c)
}

Write-Host '[4/5] fnpack 打包 ...'
Push-Location $dist
& $fnpack build --nosign -d $pkg
Pop-Location

Write-Host '[5/5] 修正 Linux 文件权限位 ...'
& $python (Join-Path $root 'tools\repack.py') (Join-Path $dist 'com.yl.signcenter.fpk')

Write-Host "完成：$(Join-Path $dist 'com.yl.signcenter.fpk')"
