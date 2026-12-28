# Package a built Flutter Windows release bundle into a versioned zip + sha256.
# Used by .github/workflows/release-clients.yml (runs on Windows PowerShell 5.1+ / pwsh).
param(
    [Parameter(Mandatory = $true)]
    [string]$Version,

    [string]$BundleDir = "clients/flutter/build/windows/x64/runner/Release",

    [string]$OutputDir = "release-assets"
)

$ErrorActionPreference = "Stop"
Set-StrictMode -Version Latest

if ($Version -notmatch '^[A-Za-z0-9][A-Za-z0-9._+-]*$') {
    throw "Unsafe version string: '$Version'"
}

$resolvedBundle = (Resolve-Path -LiteralPath $BundleDir).Path
$exePath = Join-Path $resolvedBundle "musicbox.exe"
if (-not (Test-Path -LiteralPath $exePath -PathType Leaf)) {
    throw "Expected executable not found: $exePath"
}
$dataDir = Join-Path $resolvedBundle "data"
if (-not (Test-Path -LiteralPath $dataDir -PathType Container)) {
    throw "Expected bundle data directory not found: $dataDir"
}

# media_kit Windows audio engine loads libmpv via libmpv-2.dll bundled next to exe.
$mpvDlls = @(Get-ChildItem -Path $resolvedBundle -Recurse -Filter "libmpv*.dll" -File)
if ($mpvDlls.Count -eq 0) {
    throw "Bundled libmpv DLL not found under $resolvedBundle (media_kit_libs_windows_audio missing?)"
}

if (-not (Test-Path -LiteralPath $OutputDir)) {
    New-Item -ItemType Directory -Path $OutputDir -Force | Out-Null
}
$resolvedOut = (Resolve-Path -LiteralPath $OutputDir).Path

$stagingParent = Join-Path ([System.IO.Path]::GetTempPath()) ("musicbox-win-stage-" + [guid]::NewGuid().ToString("N"))
$stagingRoot = Join-Path $stagingParent "MusicBox"
New-Item -ItemType Directory -Path $stagingRoot -Force | Out-Null

try {
    # Copy full bundle contents to staging root so zip root has musicbox.exe directly.
    Copy-Item -Path (Join-Path $resolvedBundle "*") -Destination $stagingRoot -Recurse -Force

    # Ensure libmpv DLL is directly next to musicbox.exe if plugin placed it in subfolder.
    foreach ($dll in $mpvDlls) {
        $dest = Join-Path $stagingRoot $dll.Name
        if (-not (Test-Path -LiteralPath $dest -PathType Leaf)) {
            Copy-Item -LiteralPath $dll.FullName -Destination $dest -Force
        }
    }

    $readme = @"
MusicBox $Version - клиент для Windows x64

Язык интерфейса: русский. Темы Catppuccin (Mocha, Macchiato, Frappe, Latte)
выбираются в «Настройки → Оформление» и синхронизируются с аккаунтом и веб-версией.

ЗАПУСК
  1. Распакуйте ВЕСЬ zip целиком в обычную папку (например, C:\MusicBox или папку пользователя).
     Не запускайте musicbox.exe из окна просмотра архива: папка data\ и DLL должны лежать рядом.
  2. Запустите musicbox.exe.

ТРЕБОВАНИЯ
  - Windows 10/11 x64.
  - Воспроизведение через встроенный libmpv (media_kit), уже включён в архив.
  - При сообщении об отсутствии VCRUNTIME140.dll / MSVCP140.dll установите Microsoft
    Visual C++ Redistributable 2015-2022 (x64): https://aka.ms/vs/17/release/vc_redist.x64.exe
  - SmartScreen может показать предупреждение для неподписанных сборок («Подробнее» -> «Выполнить в любом случае»).

ПЕРВЫЙ ЗАПУСК
  На экране входа нажмите «Сервер: …» и укажите адрес сервера MusicBox
  (например, http://192.168.50.51 или https://music.example.lan) — только адрес сервера,
  без суффикса /api/v1. Иконка приложения и окна — новый логотип MusicBox (Catppuccin).
"@
    $readme | Set-Content -LiteralPath (Join-Path $stagingRoot "README.txt") -Encoding UTF8 -Force

    $zipName = "musicbox-$Version-windows-x64.zip"
    $zipPath = Join-Path $resolvedOut $zipName
    if (Test-Path -LiteralPath $zipPath) { Remove-Item -LiteralPath $zipPath -Force }
    Compress-Archive -Path (Join-Path $stagingRoot "*") -DestinationPath $zipPath -CompressionLevel Optimal -Force

    if (-not (Test-Path -LiteralPath $zipPath -PathType Leaf)) {
        throw "Zip archive was not created: $zipPath"
    }
    $zipItem = Get-Item -LiteralPath $zipPath
    if ($zipItem.Length -lt 5MB) {
        throw "Zip archive unexpectedly small ($($zipItem.Length) bytes)"
    }

    $hash = (Get-FileHash -LiteralPath $zipPath -Algorithm SHA256).Hash.ToLowerInvariant()
    "$hash  $zipName" | Set-Content -LiteralPath ($zipPath + ".sha256") -Encoding ASCII -Force

    # Verify hash format (64 lowercase hex chars) and archive readability.
    if ($hash -notmatch '^[0-9a-f]{64}$') {
        throw "Unexpected SHA-256 format: $hash"
    }
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $archive = [System.IO.Compression.ZipFile]::OpenRead($zipPath)
    try {
        $entryNames = @($archive.Entries | ForEach-Object { $_.FullName -replace '\\', '/' })
        $hasExe = $false
        $hasData = $false
        $hasMpv = $false
        foreach ($name in $entryNames) {
            if ($name -eq "musicbox.exe") { $hasExe = $true }
            if ($name.StartsWith("data/")) { $hasData = $true }
            if ($name -match '(^|/)libmpv[^/]*\.dll$') { $hasMpv = $true }
        }
        if (-not $hasExe -or -not $hasData -or -not $hasMpv) {
            throw "Zip structure invalid (musicbox.exe=$hasExe, data=$hasData, libmpv=$hasMpv)"
        }
    } finally {
        $archive.Dispose()
    }

    Write-Host "Windows release archive verified: $zipPath ($([math]::Round($zipItem.Length / 1MB, 2)) MB)"
}
finally {
    if (Test-Path -LiteralPath $stagingParent) {
        Remove-Item -LiteralPath $stagingParent -Recurse -Force -ErrorAction SilentlyContinue
    }
}
