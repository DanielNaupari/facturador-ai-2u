#!/bin/sh
# Un respaldo por día en /respaldos. Revisa cada hora si falta el de hoy, así
# no se pierde el día aunque la computadora haya estado apagada o dormida.
# Conserva RESPALDOS_DIAS días y, sin límite, el primero de cada mes.
#   respaldar.sh          queda corriendo
#   respaldar.sh ahora    hace uno en este momento y termina
set -u
umask 077
DIR=/respaldos
DIAS=${RESPALDOS_DIAS:-30}

respaldar() {
  destino=$1
  tmp="$DIR/.en-curso-$$"
  if pg_dump -Fc -f "$tmp" && pg_restore --list "$tmp" >/dev/null; then
    mv "$tmp" "$destino" && echo "$(date '+%F %T') respaldo listo: ${destino##*/}"
  else
    rm -f "$tmp"
    echo "$(date '+%F %T') ERROR: no se pudo respaldar" >&2
    return 1
  fi
}

if [ "${1:-}" = ahora ]; then
  respaldar "$DIR/manual-$(date +%Y%m%d-%H%M%S).dump"
  exit
fi

while :; do
  hoy="$DIR/facturador-$(date +%Y%m%d).dump"
  mes="$DIR/mensual-$(date +%Y%m).dump"
  if [ ! -s "$hoy" ] && respaldar "$hoy"; then
    [ -s "$mes" ] || cp "$hoy" "$mes"
    # Solo se borra después de un respaldo bueno.
    find "$DIR" -maxdepth 1 -name 'facturador-*.dump' -mtime +"$DIAS" -delete
  fi
  sleep 3600
done
