#!/usr/bin/env bash
# Temporary: sync mainnet from block 0 with an empty data folder.  $1 = minutes to run
D=$HOME/nyc; mkdir -p $D; END=$((SECONDS + $1*60))
CLI="./bin/nyc-cli -datadir=$D"
# The project's own server also hosts other apps: don't download the chain from it.
post() { # context, state, text
  jq -n --arg c "$1" --arg s "$2" --arg d "$3" '{context:$c,state:$s,description:$d[0:139]}' | curl -sf -o /dev/null -X POST -H "Authorization: Bearer $GH_TOKEN" -H "Accept: application/vnd.github+json" "https://api.github.com/repos/$GITHUB_REPOSITORY/statuses/$GITHUB_SHA" -d @- || echo "status post failed"; }
start() { ./bin/nycd -datadir=$D -daemon -prune=3000 -dbcache=6000 -maxconnections=24 -listen=0 -server \
  -addnode=24.52.248.184 -addnode=202.61.244.229 -addnode=157.161.128.63 -addnode=176.31.13.198 -addnode=37.59.20.42 -addnode=66.70.182.1 -addnode=85.19.25.38; $CLI -rpcwait setban 74.208.146.8 add 31536000 2>/dev/null; }
[ -f $D/SYNCED ] && { echo "already synced"; touch debug.log; exit 0; }
start
last=-1; same=0; n=0; mil=$(cat $D/MIL 2>/dev/null || echo 0)
while [ $SECONDS -lt $END ]; do
  sleep 60
  I=$($CLI getblockchaininfo 2>&1) || { echo "RPC: $I"; pgrep nycd || { echo NODE DIED; post sync/result failure "node died"; tail -50 $D/debug.log; exit 1; }; continue; }
  B=$(jq .blocks <<<"$I"); H=$(jq .headers <<<"$I"); P=$($CLI getpeerinfo | jq -r '[.[]|"\(.addr) \(.subver) \(.synced_blocks)"]|join("; ")')
  echo "$(date -u +%H:%M) blocks $B headers $H ibd $(jq .initialblockdownload <<<"$I") disk $(du -sm $D | cut -f1)M free $(df -m --output=avail $D | tail -1)M | $P"
  grep -aE "ERROR|Misbehaving|invalid|mismatch" $D/debug.log | grep -av "banlist.dat\|peers.dat\|anchors" | tail -3
  E=$(grep -aE "ERROR|mismatch" $D/debug.log | grep -av "banlist.dat\|peers.dat\|anchors" | tail -1 | cut -c12-90)
  n=$((n+1)); [ $((n % 5)) = 1 ] && post sync/progress pending "$(date -u +%H:%M) block $B of $H; $(jq .initialblockdownload <<<"$I") ibd; err: ${E:-none}"
  while [ $B -ge $(((mil+1)*1000000)) ]; do mil=$((mil+1)); echo $mil > $D/MIL; post sync/million-$mil success "$(date -u +%H:%M) block $B of $H; err: ${E:-none}"; done
  [ "$B$H" = "$last" ] && same=$((same+1)) || same=0; last="$B$H"
  [ $same -ge 15 ] && { echo STALLED; post sync/result failure "stalled at $B of $H; err: ${E:-none}"; tail -60 $D/debug.log; break; }
  [ "$(jq .initialblockdownload <<<"$I")" = false ] && [ "$B" -gt 13300000 ] && { echo SYNCED; post sync/result success "synced at $B: $($CLI getblockhash 13300000)"; touch $D/SYNCED; $CLI getblockhash 13300000; $CLI gettxoutsetinfo; break; }
done
$CLI stop; while pgrep nycd >/dev/null; do sleep 2; done; tail -3 $D/debug.log; cp $D/debug.log ./debug.log; rm -f $D/debug.log
