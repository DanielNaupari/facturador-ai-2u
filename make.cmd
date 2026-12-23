@echo off
rem Windows: los mismos comandos del Makefile, sin instalar make. Uso: .\make arriba
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0scripts\make.ps1" %*
exit /b %ERRORLEVEL%
