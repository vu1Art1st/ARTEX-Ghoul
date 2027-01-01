@echo off
rem 控制台切 UTF-8，否则本文件里的中文在 GBK 终端下是乱码。
chcp 65001 >nul 2>&1
rem Ghoul 守护启动脚本（Windows）
rem
rem
rem 配置迁移子命令（与 start.sh 对齐，复用 scripts/ghoul-config.sh）：
rem   start.bat export-config [导出目录]
rem   start.bat import-config <导出目录>
rem   start.bat upgrade-prompts
rem 这些子命令需要 sh（Git Bash 或 WSL）。
rem
rem 用法：
rem   start.bat                  前台运行（Ctrl-C 停止）
rem   start.bat -addr :9000      额外参数原样透传给 ghoul
rem
rem 它只做一件事：把 ghoul.exe 跑起来，进程退出后按退出码决定要不要再拉起。
rem
rem   0      用户正常停止     -> 退出循环
rem   75     程序请求重启     -> 立刻重跑（页面点了"一键更新"或"回滚"）
rem   其他   崩溃             -> 退避后重跑（1->2->4…最多 60 秒）
rem
rem 下载、SHA256 校验、换装都不在这里，全部由 ghoul 自己在启动时完成
rem （selfupdate 包）。脚本保持傻瓜化，详见 start.sh 顶部的说明。

setlocal enabledelayedexpansion
cd /d "%~dp0"
rem 配置迁移子命令：复用 POSIX 实现 scripts/ghoul-config.sh。
set "CFG_FN="
if /I "%~1"=="export-config" set "CFG_FN=cmd_export_config"
if /I "%~1"=="import-config" set "CFG_FN=cmd_import_config"
if /I "%~1"=="upgrade-prompts" set "CFG_FN=cmd_upgrade_prompts"
if not defined CFG_FN goto :cfg_done
if not exist "scripts\ghoul-config.sh" (
	echo [ghoul] 找不到 scripts\ghoul-config.sh 1>&2
	exit /b 1
)
where sh >nul 2>&1
if errorlevel 1 (
	echo [ghoul] 需要 sh（Git Bash 或 WSL）才能使用配置迁移子命令 1>&2
	exit /b 1
)
sh -c '. ./scripts/ghoul-config.sh || exit 1; shift; %CFG_FN% "$@"' sh %*
exit /b %ERRORLEVEL%
:cfg_done


set "BIN=ghoul.exe"
if not exist "%BIN%" (
	echo [ghoul] 找不到可执行文件 %BIN% 1>&2
	exit /b 1
)

set "RESTART_CODE=75"
set "MAX_DELAY=60"
set /a delay=1

:loop
"%BIN%" %*
set "code=!ERRORLEVEL!"

if "!code!"=="0" (
	echo [ghoul] 正常退出
	exit /b 0
)

if "!code!"=="%RESTART_CODE%" (
	rem 更新/回滚已就绪：重跑后 ghoul 会在启动时完成换装。
	echo [ghoul] 请求重启（应用新版本）…
	set /a delay=1
	goto loop
)

echo [ghoul] 异常退出 ^(code=!code!^)，!delay!s 后重启 1>&2
rem timeout 在被重定向的控制台里会失败，用 ping 兜底（延时 N 秒需要 N+1 次）。
set /a pings=!delay!+1
ping -n !pings! 127.0.0.1 >nul 2>&1
set /a delay=!delay!*2
if !delay! gtr %MAX_DELAY% set /a delay=%MAX_DELAY%
goto loop
