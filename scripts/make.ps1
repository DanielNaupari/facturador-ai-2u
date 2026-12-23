# Equivalente del Makefile para Windows (PowerShell 5.1 o superior).
# Se llama con make.cmd desde la raiz: .\make arriba
# Si cambias un comando aqui, cambialo tambien en el Makefile.
# Solo ASCII: PowerShell 5.1 lee mal las tildes en archivos UTF-8 sin BOM.
param([string]$Comando = 'ayuda')

$ErrorActionPreference = 'Stop'
Set-Location (Split-Path -Parent $PSScriptRoot)
# Con / para que Docker y el facturador muestren la misma ruta.
$env:FACTURADOR_DIR = (Get-Location).Path.Replace('\', '/')
$Exe = Join-Path 'bin' 'facturador.exe'

function Invoke-Paso([string]$Programa, [string[]]$Argumentos) {
    if (-not (Get-Command $Programa -ErrorAction SilentlyContinue)) {
        Write-Host "Falta $Programa. Revisa los requisitos en el README (seccion Windows)."
        exit 1
    }
    & $Programa @Argumentos
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
}

function New-Env {
    if (-not (Test-Path '.env')) {
        Copy-Item '.env.example' '.env'
        Write-Host 'Se creo .env a partir de .env.example: completa la clave de tu firma.'
    }
    foreach ($d in 'secrets', 'respaldos', 'out') {
        if (-not (Test-Path $d)) { New-Item -ItemType Directory $d | Out-Null }
    }
}

function Invoke-Build { Invoke-Paso 'go' @('build', '-o', $Exe, './cmd/facturador') }
function Invoke-Db { Invoke-Paso 'docker' @('compose', 'up', '-d', '--wait', 'postgres') }

switch ($Comando) {
    'build' { Invoke-Build }
    'db' { New-Env; Invoke-Db }
    'arriba' {
        New-Env
        Invoke-Paso 'docker' @('compose', 'up', '-d', '--wait', 'postgres', 'respaldos')
        Invoke-Paso 'docker' @('compose', 'up', '-d', '--build', '--wait', '--no-deps', '--force-recreate', 'dashboard')
    }
    'respaldo' { Invoke-Paso 'docker' @('compose', 'exec', 'respaldos', 'sh', '/respaldar.sh', 'ahora') }
    'dev' { New-Env; Invoke-Build; Invoke-Db; Invoke-Paso $Exe @('serve') }
    'verificar' { New-Env; Invoke-Paso 'docker' @('compose', 'run', '--rm', '--build', 'dashboard', 'verificar') }
    'firma-prueba' {
        New-Env
        Invoke-Paso 'docker' @('compose', 'run', '--rm', '--build', '--no-deps', '-v', "$($env:FACTURADOR_DIR)/secrets:/salida",
            'dashboard', 'firma-prueba', '--salida', '/salida/firma-prueba.p12', '--clave', 'prueba123')
    }
    'test' {
        New-Env
        Invoke-Db
        if ($env:TEST_DB) { $env:FACTURADOR_TEST_DATABASE_URL = $env:TEST_DB }
        else { $env:FACTURADOR_TEST_DATABASE_URL = 'postgres://facturador:facturador@localhost:5434/facturador_test?sslmode=disable' }
        Invoke-Paso 'go' @('test', '-p', '1', './...')
    }
    default {
        Write-Host 'Uso: .\make COMANDO'
        Write-Host '  arriba        levanta la base, el dashboard, el MCP y los respaldos'
        Write-Host '  verificar     revisa que falta para facturar'
        Write-Host '  respaldo      hace una copia de la base ahora mismo'
        Write-Host '  firma-prueba  crea una firma para probar en local'
        Write-Host '  build | db | dev | test   para desarrollar (necesitan Go)'
        if ($Comando -ne 'ayuda') { exit 2 }
    }
}
