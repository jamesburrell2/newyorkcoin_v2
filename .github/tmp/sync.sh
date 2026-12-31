#!/usr/bin/env bash
# Temporary: sync mainnet from block 0 with an empty data folder.  $1 = minutes to run
D=$HOME/nyc; mkdir -p $D; END=$((SECONDS + $1*60))
CLI="./bin/nyc-cli -datadir=$D"
# The project's own server also hosts other apps: don't download the chain from it.
start() { ./bin/nycd -datadir=$D -daemon -prune=3000 -dbcache=6000 -maxconnections=24 -listen=0 -server \
  -addnode=24.52.248.184 -addnode=202.61.244.229 -addnode=157.161.128.63 -addnode=176.31.13.198 -addnode=37.59.20.42 -addnode=66.70.182.1 -addnode=85.19.25.38; $CLI -rpcwait setban 74.208.146.8 add 31536000 2>/dev/null; }
[ -f $D/SYNCED ] && { echo "already synced"; touch debug.log; exit 0; }
start
last=-1; same=0
while [ $SECONDS -lt $END ]; do
  sleep 60
  I=$($CLI getblockchaininfo 2>&1) || { echo "RPC: $I"; pgrep nycd || { echo NODE DIED; tail -50 $D/debug.log; exit 1; }; continue; }
  B=$(jq .blocks <<<"$I"); H=$(jq .headers <<<"$I"); P=$($CLI getpeerinfo | jq -r '[.[]|"\(.addr) \(.subver) \(.synced_blocks)"]|join("; ")')
  echo "$(date -u +%H:%M) blocks $B headers $H ibd $(jq .initialblockdownload <<<"$I") disk $(du -sm $D | cut -f1)M free $(df -m --output=avail $D | tail -1)M | $P"
  grep -aE "ERROR|Misbehaving|invalid|mismatch" $D/debug.log | grep -av "banlist.dat\|peers.dat\|anchors" | tail -3
  [ "$B$H" = "$last" ] && same=$((same+1)) || same=0; last="$B$H"
  [ $same -ge 15 ] && { echo STALLED; tail -60 $D/debug.log; break; }
  [ "$(jq .initialblockdownload <<<"$I")" = false ] && [ "$B" -gt 13300000 ] && { echo SYNCED; touch $D/SYNCED; $CLI getblockhash 13300000; $CLI gettxoutsetinfo; break; }
done
$CLI stop; while pgrep nycd >/dev/null; do sleep 2; done; tail -3 $D/debug.log; cp $D/debug.log ./debug.log; rm -f $D/debug.log
