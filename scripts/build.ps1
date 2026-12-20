[CmdletBinding()]
param(
    [Parameter(Position = 0)]
    [ValidateSet("linux", "windows")]
    [string]$Target = "linux"
)

$ErrorActionPreference = "Stop"
$Target = $Target.ToLowerInvariant()
$root = Split-Path -Parent $PSScriptRoot
$frontend = Join-Path $root "frontend"
$backend = Join-Path $root "backend"
$toolchain = Join-Path $root ".local/toolchains/windows-amd64"
$registry = "https://registry.npmmirror.com"

function Invoke-Checked {
    param([string]$File, [string[]]$Arguments)
    & $File @Arguments
    if ($LASTEXITCODE -ne 0) {
        throw "$(Split-Path -Leaf $File) exited with code $LASTEXITCODE."
    }
}

function Get-ArchiveSHA256 {
    param([string]$File)
    $stream = [IO.File]::OpenRead($File)
    try {
        $algorithm = [Security.Cryptography.SHA256]::Create()
        try {
            return [BitConverter]::ToString($algorithm.ComputeHash($stream)).Replace("-", "")
        } finally {
            $algorithm.Dispose()
        }
    } finally {
        $stream.Dispose()
    }
}

function Install-PortableTool {
    param(
        [string[]]$Urls, [string]$SHA256, [string]$Directory,
        [string]$ArchiveDirectory, [string]$Entrypoint
    )
    $destination = Join-Path $toolchain $Directory
    $entry = Join-Path $destination $Entrypoint
    if (Test-Path -LiteralPath $entry -PathType Leaf) {
        return $entry
    }

    $null = New-Item -ItemType Directory -Path $toolchain -Force
    $archive = Join-Path $toolchain ($Urls[0].Split("/")[-1])
    if (!(Test-Path -LiteralPath $archive -PathType Leaf) -or
        (Get-ArchiveSHA256 $archive) -ne $SHA256) {
        $verified = $false
        foreach ($url in $Urls) {
            Write-Host "Downloading $Directory from $url"
            & curl.exe --fail --location --silent --show-error --connect-timeout 15 --max-time 300 `
                --speed-limit 1024 --speed-time 20 --output $archive $url
            if ($LASTEXITCODE -eq 0) {
                if ((Get-ArchiveSHA256 $archive) -ne $SHA256) {
                    Write-Host "SHA-256 mismatch for $url."
                    continue
                }
                $verified = $true
                break
            }
        }
        if (!$verified) {
            throw "Could not download and verify $Directory."
        }
    }

    $staging = Join-Path $toolchain ([Guid]::NewGuid().ToString("N"))
    $null = New-Item -ItemType Directory -Path $staging
    Invoke-Checked "tar.exe" @("-xf", $archive, "-C", $staging) | Out-Host
    $extracted = Join-Path $staging $ArchiveDirectory
    if (!(Test-Path -LiteralPath (Join-Path $extracted $Entrypoint) -PathType Leaf)) {
        throw "Missing $Entrypoint in $archive."
    }
    if (Test-Path -LiteralPath $destination) {
        throw "Tool directory already exists but is incomplete: $destination"
    }
    $resolved = (Resolve-Path -LiteralPath $extracted).Path
    $workspacePrefix = $root.TrimEnd("\") + "\"
    if (!$resolved.StartsWith($workspacePrefix, [StringComparison]::OrdinalIgnoreCase) -or
        !$destination.StartsWith($workspacePrefix, [StringComparison]::OrdinalIgnoreCase)) {
        throw "Toolchain paths must stay inside the repository."
    }
    [IO.Directory]::Move($resolved, $destination)
    Remove-Item -LiteralPath $staging
    return $entry
}

function Find-ToolVersion {
    param([string]$File, [string]$Argument, [string]$Pattern)
    if (!$File) { return $null }
    $output = & $File $Argument 2>$null
    if ($LASTEXITCODE -eq 0 -and ($output -join " ") -match $Pattern) {
        return [version]$Matches[1]
    }
    return $null
}

function Convert-ToWslPath {
    param([string]$WindowsPath)
    $normalized = $WindowsPath -replace '\\', '/'
    if ($normalized -match '^([A-Za-z]):(.*)$') {
        return "/mnt/$($Matches[1].ToLowerInvariant())$($Matches[2])"
    }
    return $normalized
}

function Invoke-GoTests {
    $wsl = (Get-Command "wsl.exe" -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1).Source
    if ($wsl) {
        $backendWsl = Convert-ToWslPath $backend
        Write-Host "Running Go tests in WSL (native Linux, matching the production target)."
        # wsl.exe writes a localhost-forwarding notice to stderr; under Windows PowerShell 5.1
        # with ErrorActionPreference=Stop, redirecting stderr turns that notice into a terminating
        # NativeCommandError. Lower the preference for this call so we can judge by exit code.
        $savedEap = $ErrorActionPreference
        try {
            $ErrorActionPreference = "Continue"
            $output = & $wsl bash -lc "cd '$backendWsl' && export GOTOOLCHAIN=local && export GOPROXY='$env:GOPROXY' && go test ./..." 2>&1
            $code = $LASTEXITCODE
        } finally {
            $ErrorActionPreference = $savedEap
        }
        $output | ForEach-Object { Write-Host $_ }
        if ($code -ne 0) {
            throw "Go tests failed under WSL (exit code $code)."
        }
        return
    }

    Write-Host "WSL not available; running Go tests natively on Windows (GOOS=windows)."
    $savedGoos = $env:GOOS
    try {
        $env:GOOS = "windows"
        Push-Location -LiteralPath $backend
        try {
            Invoke-Checked $go @("test", "./...")
        } finally {
            Pop-Location
        }
    } finally {
        $env:GOOS = $savedGoos
    }
}

try {
    $env:GOTOOLCHAIN = "local"
    if (!$env:GOPROXY) { $env:GOPROXY = "https://goproxy.cn,https://proxy.golang.org,direct" }
    $env:npm_config_registry = $registry

    Write-Host "[1/7] Checking Go, Node.js, pnpm and UPX"
    $go = (Get-Command "go.exe" -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1).Source
    $goVersion = Find-ToolVersion $go "version" "\bgo(\d+\.\d+(?:\.\d+)?)\s"
    if (!$goVersion -or $goVersion -lt [version]"1.25") {
        $go = Install-PortableTool `
            @("https://mirrors.aliyun.com/golang/go1.25.1.windows-amd64.zip",
              "https://golang.google.cn/dl/go1.25.1.windows-amd64.zip") `
            "4a974de310e7ee1d523d2fcedb114ba5fa75408c98eb3652023e55ccf3fa7cab" `
            "go1.25.1" "go" "bin/go.exe"
        $env:GOROOT = Split-Path -Parent (Split-Path -Parent $go)
    }
    Invoke-Checked $go @("version")

    $node = (Get-Command "node.exe" -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1).Source
    $nodeVersion = Find-ToolVersion $node "--version" "^v(\d+\.\d+\.\d+)$"
    if (!$nodeVersion -or $nodeVersion -lt [version]"22.13.0") {
        $node = Install-PortableTool `
            "https://npmmirror.com/mirrors/node/v24.14.0/node-v24.14.0-win-x64.zip" `
            "313fa40c0d7b18575821de8cb17483031fe07d95de5994f6f435f3b345f85c66" `
            "node-v24.14.0" "node-v24.14.0-win-x64" "node.exe"
    }
    Invoke-Checked $node @("--version")
    $env:Path = "$(Split-Path -Parent $node);$(Split-Path -Parent $go);$env:Path"

    $pnpmVersion = [version]"10.32.1"
    $pnpm = (Get-Command "pnpm.exe", "pnpm.cmd" -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1).Source
    $pnpmArgs = @()
    if ((Find-ToolVersion $pnpm "--version" "^(\d+\.\d+\.\d+)$") -ne $pnpmVersion) {
        $pnpmArgs = @(Install-PortableTool `
            "$registry/pnpm/-/pnpm-$pnpmVersion.tgz" `
            "9b943b94bc8f55efb993aad8e44b538e6b091e60a9e4a944dcde869855f233e3" `
            "pnpm-$pnpmVersion" "package" "bin/pnpm.cjs")
        $pnpm = $node
    }
    Invoke-Checked $pnpm ($pnpmArgs + "--version")

    $upx = (Get-Command "upx.exe" -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1).Source
    $upxVersion = Find-ToolVersion $upx "--version" "^upx (\d+\.\d+\.\d+)\b"
    if (!$upxVersion -or $upxVersion -lt [version]"5.2.0") {
        $upx = Install-PortableTool `
            "https://github.com/upx/upx/releases/download/v5.2.0/upx-5.2.0-win64.zip" `
            "b471ebf1b7f20f4a89150264ed9a008a2a5bfd247f3c6d1184a75bb59ca08f5d" `
            "upx-5.2.0" "upx-5.2.0-win64" "upx.exe"
    }

    Push-Location -LiteralPath $frontend
    try {
        Write-Host "[2/7] Installing locked frontend dependencies"
        Invoke-Checked $pnpm ($pnpmArgs + @("install", "--frozen-lockfile", "--prod=false", "--registry", $registry))
        Write-Host "[3/7] Running frontend tests (gate: all tests must pass before build)"
        Invoke-Checked $pnpm ($pnpmArgs + @("run", "test"))
        Write-Host "[4/7] Building and embedding the frontend"
        Invoke-Checked $pnpm ($pnpmArgs + @("run", "build"))
    } finally {
        Pop-Location
    }

    Write-Host "[5/7] Running Go tests (gate: all tests must pass before build)"
    Invoke-GoTests

    $env:GOOS = $Target
    $env:GOARCH = "amd64"
    $env:GOAMD64 = "v1"
    $env:CGO_ENABLED = "0"
    $filename = if ($Target -eq "windows") { "openvos.exe" } else { "openvos" }
    $output = Join-Path $backend $filename
    Push-Location -LiteralPath $backend
    try {
        Write-Host "[6/7] Building Go binary for $Target/amd64"
        Invoke-Checked $go @("build", "-mod=readonly", "-trimpath", "-tags", "web", "-o", $output, "./cmd/openvos")
    } finally {
        Pop-Location
    }
    Write-Host "[7/7] Compressing and verifying the binary with UPX"
    Invoke-Checked $upx @("--best", "--lzma", $output)
    Invoke-Checked $upx @("-t", $output)
    Write-Host "Build complete: $output"
} catch {
    [Console]::Error.WriteLine($_.Exception.Message)
    exit 1
}
