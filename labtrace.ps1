# LabTrace PowerShell Script
# ===========================
# 兼容 Makefile 功能的 PowerShell 版本
# 用法: .\labtrace.ps1 <command> [-Force]
# 所有路径以脚本所在目录为基准，与调用时的当前目录无关。
# stop/clean 只操作脚本目录下的 PID 文件与已知产物，且结束进程前
# 会校验目标进程确实是 labtrace，避免误杀 PID 复用的无关进程。

param(
    [Parameter(Position = 0)]
    [string]$Command = "help",

    [switch]$Force
)

# --- 配置 ---

$ScriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
if (-not $ScriptDir) { $ScriptDir = (Get-Location).Path }
Set-Location $ScriptDir

$AppName = "labtrace"
$ExePath = Join-Path $ScriptDir "$AppName.exe"
$PidFile = Join-Path $ScriptDir ".labtrace.pid"
$EnvFile = Join-Path $ScriptDir ".env"

# --- 颜色输出函数 ---
function Write-Color {
    param([string]$Color, [string]$Prefix, [string]$Message)
    $colorMap = @{
        "GREEN"  = "Green"
        "YELLOW" = "Yellow"
        "RED"    = "Red"
        "CYAN"   = "Cyan"
    }
    $c = $colorMap[$Color]
    if ($c) {
        Write-Host "[$Prefix] " -ForegroundColor $c -NoNewline
    } else {
        Write-Host "[$Prefix] " -NoNewline
    }
    Write-Host $Message
}

# --- 自动探测 MSYS2，将 mingw64\bin 加入 PATH ---
function Initialize-MSYS2 {
    $hasGcc = Get-Command gcc -ErrorAction SilentlyContinue
    if ($hasGcc) { return }

    $candidates = @()
    if ($env:MSYS2_ROOT) { $candidates += Join-Path $env:MSYS2_ROOT "mingw64\bin" }
    $candidates += "C:\msys64\mingw64\bin"
    $candidates += "C:\msys2\mingw64\bin"

    foreach ($dir in $candidates) {
        if ($dir -and (Test-Path (Join-Path $dir "gcc.exe"))) {
            $env:PATH = "$dir;$env:PATH"
            Write-Color "YELLOW" "build" "已自动添加 MSYS2 到 PATH: $dir"
            return
        }
    }
}

# --- 读取配置：环境变量优先，其次 .env（取最后一行，处理引号/空格/CRLF），最后默认值 ---
# 与应用本身（godotenv 不覆盖环境变量）的优先级一致。
function Get-EnvValue {
    param([string]$Name, [string]$Default)
    $fromEnv = [System.Environment]::GetEnvironmentVariable($Name)
    if ($fromEnv) { return $fromEnv.Trim() }
    if (Test-Path $EnvFile) {
        $value = $null
        foreach ($line in (Get-Content $EnvFile -ErrorAction SilentlyContinue)) {
            if ($line -match "^\s*$Name\s*=\s*(.*?)\s*$") {
                $value = $Matches[1].Trim("`r").Trim()
                if (($value.StartsWith('"') -and $value.EndsWith('"')) -or
                    ($value.StartsWith("'") -and $value.EndsWith("'"))) {
                    $value = $value.Substring(1, $value.Length - 2)
                }
            }
        }
        if ($value) { return $value }
    }
    return $Default
}

function Get-Port { return Get-EnvValue "PORT" "8080" }
function Get-HostAddr { return Get-EnvValue "HOST" "127.0.0.1" }
function Get-DbPath { return Get-EnvValue "DB_PATH" "data/labtrace.db" }

# --- 获取版本信息 ---
function Get-Version {
    $ver = git describe --tags --always --dirty 2>$null
    if (-not $ver) { $ver = "dev" }
    return $ver
}

# --- 获取构建时间 ---
function Get-BuildTime {
    return [DateTime]::UtcNow.ToString("yyyy-MM-ddTHH:mm:ss\Z")
}

# --- 读取 PID 文件（内容须为纯数字且 >1，否则视为无效） ---
function Get-Pid {
    if (Test-Path $PidFile) {
        try {
            $raw = (Get-Content $PidFile -Raw -ErrorAction Stop).Trim()
            if ($raw -match '^\d+$') {
                $parsed = [int]$raw
                if ($parsed -gt 1) { return $parsed }
            }
            return $null
        } catch {
            return $null
        }
    }
    return $null
}

# --- 检查进程是否运行 ---
function Test-ProcessRunning {
    param([int]$ProcessId)
    try {
        $null = Get-Process -Id $ProcessId -ErrorAction Stop
        return $true
    } catch {
        return $false
    }
}

# --- 校验进程确实是 labtrace（防 PID 复用误杀） ---
function Test-IsLabtrace {
    param([int]$ProcessId)
    try {
        $proc = Get-Process -Id $ProcessId -ErrorAction Stop
        return ($proc.ProcessName -eq $AppName)
    } catch {
        return $false
    }
}

function Get-ProcessDesc {
    param([int]$ProcessId)
    try {
        $proc = Get-Process -Id $ProcessId -ErrorAction Stop
        return "$ProcessId $($proc.ProcessName)"
    } catch {
        return "$ProcessId (已退出)"
    }
}

# --- 检查端口占用（只返回 LISTEN 状态的 PID 数组） ---
function Get-ProcessOnPort {
    param([string]$Port)
    # 优先使用 Get-NetTCPConnection (PowerShell 5.0+, 无语言环境依赖)
    try {
        $connections = Get-NetTCPConnection -LocalPort $Port -State Listen -ErrorAction SilentlyContinue
        if ($connections) {
            return @($connections | ForEach-Object { $_.OwningProcess } | Where-Object { $_ -gt 0 } | Sort-Object -Unique)
        }
        return @()
    } catch {
        # 回退到 netstat
    }
    # netstat 回退方案：只认 LISTENING 行，且本地地址端口须精确匹配
    try {
        $pids = @()
        foreach ($line in (netstat -ano)) {
            $parts = ($line.ToString().Trim() -split '\s+')
            if ($parts.Count -ge 5 -and $parts[0] -eq 'TCP' -and $parts[3] -eq 'LISTENING' -and
                $parts[1] -match ":$Port$") {
                $procId = $parts[-1]
                if ($procId -match '^\d+$' -and [int]$procId -gt 0 -and [int]$procId -notin $pids) {
                    $pids += [int]$procId
                }
            }
        }
        return $pids
    } catch {
        return @()
    }
}

# --- PS 5.1 的 Start-Process 在环境变量块含大小写重复项（如 Path/PATH）时会抛
# "已添加项...Path...PATH" 异常。启动前在当前会话内去重（仅保留先出现的项）。 ---
function Repair-EnvDuplicates {
    $seenEnv = @{}
    foreach ($k in @([System.Environment]::GetEnvironmentVariables().Keys)) {
        $lk = ([string]$k).ToLower()
        if ($seenEnv.ContainsKey($lk)) {
            [System.Environment]::SetEnvironmentVariable($k, $null)
        } else {
            $seenEnv[$lk] = $true
        }
    }
}

# --- 等待进程存活且端口可连（最多约 10 秒） ---
function Wait-Ready {
    param([int]$ProcessId, [string]$HostAddr, [string]$Port, [string]$ErrLog)
    $checkHost = $HostAddr
    if ($checkHost -in @("0.0.0.0", "::", "")) { $checkHost = "127.0.0.1" }
    for ($i = 0; $i -lt 50; $i++) {
        if (-not (Test-ProcessRunning $ProcessId)) {
            Write-Color "RED" "start" "进程已退出，最近错误日志如下:"
            if ($ErrLog -and (Test-Path $ErrLog)) {
                Get-Content $ErrLog -Tail 20 -ErrorAction SilentlyContinue | Write-Host -ForegroundColor Red
            }
            return $false
        }
        $client = New-Object System.Net.Sockets.TcpClient
        try {
            $async = $client.BeginConnect($checkHost, [int]$Port, $null, $null)
            if ($async.AsyncWaitHandle.WaitOne(200) -and $client.Connected) {
                $client.Close()
                return $true
            }
        } catch {
            # 端口未就绪，继续等
        } finally {
            $client.Close()
        }
        Start-Sleep -Milliseconds 200
    }
    Write-Color "RED" "start" "进程存活但端口 $Port 在 10 秒内未就绪，请检查日志"
    return $false
}

# =============================================
# 命令实现
# =============================================

function Invoke-Help {
    Write-Host "LabTrace PowerShell Script" -ForegroundColor Cyan
    Write-Host "========================="
    Write-Host ""
    Write-Host "用法: .\labtrace.ps1 <command> [-Force]" -ForegroundColor Green
    Write-Host ""
    Write-Host "命令列表:" -ForegroundColor Green
    Write-Host "  build      编译生成可执行二进制文件"
    Write-Host "  dev        开发者模式运行（日志追加到 dev.log，超 5MB 自动轮转一份）"
    Write-Host "  run        生产模式运行（日志追加到 labtrace.log）"
    Write-Host "  stop       优雅关闭应用（校验进程身份）"
    Write-Host "  test       运行单元测试"
    Write-Host "  lint       代码静态检查（go vet + gofmt）"
    Write-Host "  audit      映射一致性审计（只读，数据库路径取 DB_PATH 配置）"
    Write-Host "  clean      清理脚本目录构建产物与日志（保留 data/；运行中拒绝执行）"
    Write-Host "  clean-cache 清理整个 Go 缓存（影响所有 Go 项目，慎用）"
    Write-Host "  rebuild    先清理再编译"
    Write-Host "  restart    先停止再启动"
    Write-Host "  help       显示帮助信息"
    Write-Host ""
    Write-Host "选项:"
    Write-Host "  -Force     stop 时跳过交互确认，强杀占用端口的 labtrace 进程（非 labtrace 进程仍拒绝）"
    Write-Host ""
    Write-Host "当前配置: HOST=$(Get-HostAddr) PORT=$(Get-Port) DB_PATH=$(Get-DbPath)"
}

function Invoke-Build {
    Write-Color "CYAN" "build" "编译 $AppName..."
    $version = Get-Version
    $buildTime = Get-BuildTime
    $ldflags = "-s -w -X main.version=$version -X main.buildTime=$buildTime"

    # 检查 C 编译器（go-sqlite3 需要 cgo）
    Initialize-MSYS2
    $hasGcc = Get-Command gcc -ErrorAction SilentlyContinue
    if (-not $hasGcc) {
        Write-Color "RED" "build" "未找到 gcc，go-sqlite3 需要 CGO 支持"
        Write-Host "  请安装 MSYS2 并安装 mingw-w64-x86_64-toolchain" -ForegroundColor Yellow
        Write-Host "  或将 C:\msys64\mingw64\bin 添加到系统 PATH" -ForegroundColor Yellow
        exit 1
    }

    # 编译前进行静态检查，失败即中止
    go vet ./...
    if ($LASTEXITCODE -ne 0) {
        Write-Color "RED" "build" "go vet 失败 (exit code: $LASTEXITCODE)，已中止编译"
        exit $LASTEXITCODE
    }
    $env:CGO_ENABLED = "1"
    go build -ldflags "$ldflags" -o $ExePath .
    if ($LASTEXITCODE -eq 0) {
        Write-Color "GREEN" "build" "编译完成: $ExePath (version: $version)"
    } else {
        Write-Color "RED" "build" "编译失败 (exit code: $LASTEXITCODE)"
        exit $LASTEXITCODE
    }
}

# --- dev/run 共用启动逻辑 ---
function Start-App {
    param(
        [string]$Mode,        # debug / release
        [string]$Label,       # dev / run
        [string]$LogFile,     # 标准输出日志（脚本目录内）
        [string]$ErrLogFile   # 标准错误日志（脚本目录内）
    )

    # 检查旧进程
    if (Test-Path $PidFile) {
        Write-Color "YELLOW" $Label "检测到 PID 文件，尝试先停止旧进程..."
        Invoke-Stop -Force:$true
    }

    # 检查二进制
    if (-not (Test-Path $ExePath)) {
        Write-Color "YELLOW" $Label "二进制文件不存在，先编译..."
        Invoke-Build
    }

    $hostAddr = Get-HostAddr
    $port = Get-Port
    Write-Color "CYAN" $Label "以 $Mode 模式启动 http://${hostAddr}:$port ..."

    # 日志轮转：超过 5MB 时保留一份 .1
    foreach ($log in @($LogFile, $ErrLogFile)) {
        if ((Test-Path $log) -and (Get-Item $log).Length -gt 5MB) {
            Move-Item $log "$log.1" -Force -ErrorAction SilentlyContinue
        }
    }

    Repair-EnvDuplicates
    $savedEnv = $env:GIN_MODE
    $env:GIN_MODE = $Mode
    try {
        $proc = Start-Process -FilePath $ExePath -WorkingDirectory $ScriptDir -WindowStyle Hidden -PassThru `
            -RedirectStandardOutput $LogFile -RedirectStandardError $ErrLogFile
    } finally {
        $env:GIN_MODE = $savedEnv
    }
    $procId = $proc.Id
    $procId | Out-File -FilePath $PidFile -Encoding ASCII

    if (Wait-Ready $procId $hostAddr $port $ErrLogFile) {
        Write-Color "GREEN" $Label "已启动 (PID: $procId, http://${hostAddr}:$port, 日志: $LogFile)"
        Write-Host "提示: 进程在后台运行，使用 Get-Content -Path '$LogFile' -Wait 查看实时日志" -ForegroundColor Gray
    } else {
        Write-Color "RED" $Label "启动失败"
        if (Test-Path $PidFile) { Remove-Item $PidFile -ErrorAction SilentlyContinue }
        exit 1
    }
}

function Invoke-Dev {
    Start-App -Mode "debug" -Label "dev" `
        -LogFile (Join-Path $ScriptDir "dev.log") `
        -ErrLogFile (Join-Path $ScriptDir "dev.err.log")
}

function Invoke-Run {
    Start-App -Mode "release" -Label "run" `
        -LogFile (Join-Path $ScriptDir "labtrace.log") `
        -ErrLogFile (Join-Path $ScriptDir "labtrace.err.log")
}

# --- 通过 PID 文件优雅停止进程 ---
function Stop-ByPidFile {
    if (-not (Test-Path $PidFile)) { return $false }
    $savedPid = Get-Pid
    if (-not $savedPid) {
        Write-Color "YELLOW" "stop" "PID 文件内容无效，已清理（未发送任何信号）"
        Remove-Item $PidFile -ErrorAction SilentlyContinue
        return $false
    }

    if (-not (Test-ProcessRunning $savedPid)) {
        Write-Color "YELLOW" "stop" "PID $savedPid 已不存在，清理 PID 文件"
        Remove-Item $PidFile -ErrorAction SilentlyContinue
        return $false
    }

    if (-not (Test-IsLabtrace $savedPid)) {
        Write-Color "RED" "stop" "PID $savedPid 不是 labtrace 进程，拒绝发送信号: $(Get-ProcessDesc $savedPid)"
        Write-Color "YELLOW" "stop" "PID 文件可能已过期；确认无误后可手动删除 $PidFile"
        exit 1
    }

    Write-Color "CYAN" "stop" "正在停止进程 (PID: $savedPid)..."

    # 优先使用 taskkill 发送关闭信号（Windows 上触发 Go 信号处理器的优雅关闭）
    taskkill /PID $savedPid 2>$null | Out-Null

    # 等待最多 5 秒
    $waited = 0
    while ($waited -lt 5 -and (Test-ProcessRunning $savedPid)) {
        Start-Sleep -Seconds 1
        $waited++
    }

    if (Test-ProcessRunning $savedPid) {
        if (Test-IsLabtrace $savedPid) {
            Write-Color "YELLOW" "stop" "进程未在 5 秒内退出，强制终止"
            Stop-Process -Id $savedPid -Force -ErrorAction SilentlyContinue
        } else {
            Write-Color "RED" "stop" "PID $savedPid 身份已变化，拒绝强制终止"
            exit 1
        }
    } else {
        Write-Color "GREEN" "stop" "进程已退出"
    }
    Remove-Item $PidFile -ErrorAction SilentlyContinue
    return $true
}

# --- 端口清理（只杀 LISTEN 且确认为 labtrace 的进程） ---
function Invoke-PortCleanup {
    param([switch]$Force)
    $port = Get-Port
    $portPids = @(Get-ProcessOnPort $port)
    if ($portPids.Count -eq 0) { return }

    Write-Host ""
    Write-Color "RED" "stop" "端口 $port 仍被以下 LISTEN 进程占用:"
    foreach ($p in $portPids) { Write-Host "  $(Get-ProcessDesc $p)" }

    $labtracePids = @($portPids | Where-Object { Test-IsLabtrace $_ })
    $otherPids = @($portPids | Where-Object { -not (Test-IsLabtrace $_) })
    foreach ($p in $otherPids) {
        Write-Color "RED" "stop" "进程 $p 不是 labtrace，即使 -Force 也拒绝强杀，请手动处理"
    }
    if ($labtracePids.Count -eq 0) { return }

    $shouldKill = [bool]$Force
    if (-not $shouldKill -and [Environment]::UserInteractive) {
        $shouldKill = (Read-Host "是否强制结束占用端口的 labtrace 进程？[y/N]") -eq "y"
    } elseif (-not $shouldKill) {
        Write-Color "YELLOW" "stop" "非交互模式，跳过端口清理（可用 -Force 强杀 labtrace 残留进程）"
        return
    }
    if (-not $shouldKill) {
        Write-Color "YELLOW" "stop" "已跳过，端口 $port 仍被占用"
        return
    }

    foreach ($p in $labtracePids) {
        if (Test-IsLabtrace $p) {
            Stop-Process -Id $p -Force -ErrorAction SilentlyContinue
            Write-Color "GREEN" "stop" "已强制终止 labtrace 进程 $p"
        }
    }
}

function Invoke-Stop {
    param([switch]$Force)
    Write-Color "CYAN" "stop" "正在停止..."
    $null = Stop-ByPidFile
    Invoke-PortCleanup -Force:$Force
}

function Invoke-Test {
    Write-Color "CYAN" "test" "运行测试..."
    go test -v ./...
    if ($LASTEXITCODE -ne 0) {
        Write-Color "RED" "test" "测试失败 (exit code: $LASTEXITCODE)"
        exit $LASTEXITCODE
    }
    Write-Color "GREEN" "test" "测试完成"
}

function Invoke-Lint {
    Write-Color "CYAN" "lint" "运行 go vet..."
    go vet ./...
    if ($LASTEXITCODE -ne 0) {
        Write-Color "RED" "lint" "go vet 失败 (exit code: $LASTEXITCODE)"
        exit $LASTEXITCODE
    }
    $unformatted = gofmt -l .
    if ($LASTEXITCODE -ne 0) {
        Write-Color "RED" "lint" "gofmt 执行失败 (exit code: $LASTEXITCODE)"
        exit $LASTEXITCODE
    }
    if ($unformatted) {
        Write-Color "RED" "lint" "以下文件未 gofmt:"
        $unformatted | Write-Host
        exit 1
    }
    Write-Color "GREEN" "lint" "检查完成"
}

function Invoke-Audit {
    $dbPath = Get-DbPath
    Write-Color "CYAN" "audit" "审计 report_items 与匹配规则的一致性 (DB: $dbPath)..."
    Initialize-MSYS2
    $env:CGO_ENABLED = "1"
    go run ./cmd/audit -db $dbPath
    if ($LASTEXITCODE -ne 0) {
        Write-Color "RED" "audit" "审计未通过 (exit code: $LASTEXITCODE)"
        exit $LASTEXITCODE
    }
    Write-Color "GREEN" "audit" "审计完成"
}

function Invoke-Clean {
    $savedPid = Get-Pid
    if ($savedPid -and (Test-IsLabtrace $savedPid)) {
        Write-Color "RED" "clean" "labtrace 正在运行 (PID: $savedPid)，请先 stop 再 clean"
        exit 1
    }

    Write-Color "CYAN" "clean" "清理脚本目录构建产物..."
    if (Test-Path $ExePath) {
        try {
            Remove-Item $ExePath -Force -ErrorAction Stop
            Write-Color "GREEN" "clean" "已删除二进制文件: $ExePath"
        } catch {
            Write-Color "RED" "clean" "删除 $ExePath 失败（可能仍被运行中进程锁定）: $($_.Exception.Message)"
            exit 1
        }
    }

    # 只删脚本目录下已知日志/临时产物，不动其他文件
    $knownFiles = @("dev.log", "dev.log.1", "dev.err.log", "dev.err.log.1",
                    "labtrace.log", "labtrace.log.1", "labtrace.err.log", "labtrace.err.log.1",
                    ".labtrace.pid")
    foreach ($name in $knownFiles) {
        $path = Join-Path $ScriptDir $name
        if (Test-Path $path) { Remove-Item $path -Force -ErrorAction SilentlyContinue }
    }
    foreach ($filter in @("*.out", "*.test")) {
        Get-ChildItem -Path $ScriptDir -Filter $filter -File -ErrorAction SilentlyContinue |
            Remove-Item -Force -ErrorAction SilentlyContinue
    }
    $tmpDir = Join-Path $ScriptDir "tmp"
    if (Test-Path $tmpDir) { Remove-Item $tmpDir -Recurse -Force -ErrorAction SilentlyContinue }

    Write-Color "GREEN" "clean" "已清理（保留 data/ 目录；Go 缓存未清，需要时用 clean-cache）"
}

function Invoke-CleanCache {
    Write-Color "YELLOW" "clean-cache" "清理 Go 缓存（影响本机所有 Go 项目）..."
    go clean -cache -testcache
    if ($LASTEXITCODE -ne 0) {
        Write-Color "RED" "clean-cache" "清理失败 (exit code: $LASTEXITCODE)"
        exit $LASTEXITCODE
    }
    Write-Color "GREEN" "clean-cache" "Go 缓存已清理"
}

function Invoke-Rebuild {
    Invoke-Clean
    Invoke-Build
}

function Invoke-Restart {
    Invoke-Stop -Force:$Force
    Invoke-Run
}

# =============================================
# 入口
# =============================================

# .env 不是强制的（应用有默认值）；缺失时仅对启动类命令提醒，stop 永不被拦截。
if ($Command.ToLower() -in @("dev", "run", "rebuild", "restart") -and -not (Test-Path $EnvFile)) {
    Write-Color "YELLOW" "warn" "未找到 .env，将使用默认配置（HOST=127.0.0.1 PORT=8080，无 OCR 凭证）。建议复制 .env.example 并配置。"
}

switch ($Command.ToLower()) {
    "build"       { Invoke-Build }
    "dev"         { Invoke-Dev }
    "run"         { Invoke-Run }
    "stop"        { Invoke-Stop -Force:$Force }
    "test"        { Invoke-Test }
    "lint"        { Invoke-Lint }
    "audit"       { Invoke-Audit }
    "clean"       { Invoke-Clean }
    "clean-cache" { Invoke-CleanCache }
    "rebuild"     { Invoke-Rebuild }
    "restart"     { Invoke-Restart }
    "help"        { Invoke-Help }
    default       {
        Write-Color "RED" "error" "未知命令: $Command"
        Write-Host "使用 '.\labtrace.ps1 help' 查看可用命令"
        exit 1
    }
}
