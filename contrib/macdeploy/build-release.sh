#!/usr/bin/env bash
# Copyright (c) 2026 The NewYorkCoin Core developers
# Distributed under the MIT software license, see the accompanying
# file COPYING or http://www.opensource.org/licenses/mit-license.php.
#
# Build the macOS desktop wallet on a Mac with Homebrew, pack it as a DMG and
# check that it runs without Homebrew.  Used by build-macos.yml and release.yml.
#
# Usage, from the top of the source tree: contrib/macdeploy/build-release.sh <output.dmg>
export LC_ALL=C
set -euo pipefail

OUT="$1"
APP=NewYorkCoin-Qt.app
BREW="$(brew --prefix)"
# Homebrew has no ready-made Qt 5 for Intel Macs; set QT_DIR to use another copy.
QT="${QT_DIR:-$(brew --prefix qt@5)}"
JOBS="$(sysctl -n hw.logicalcpu)"
BDB_PREFIX=/tmp/bdb4
# Homebrew's libraries only run on the macOS version they were built for, or newer.
MACOS_MIN="$(sw_vers -productVersion | cut -d. -f1).0"
export MACOSX_DEPLOYMENT_TARGET="$MACOS_MIN"

step() { echo "::group::$*"; }
endstep() { echo "::endgroup::"; }

step "Build BDB 4.8"
if [ ! -f "$BDB_PREFIX/lib/libdb_cxx-4.8.a" ]; then
  rm -rf /tmp/bdb-src && mkdir /tmp/bdb-src
  curl -fsSL -o /tmp/bdb-src/db.tar.gz https://download.oracle.com/berkeley-db/db-4.8.30.NC.tar.gz
  echo "12edc0df75bf9abd7f82f821795bcee50f42cb2e5f76a6a281b85732798364ef  /tmp/bdb-src/db.tar.gz" | shasum -a 256 -c
  tar xzf /tmp/bdb-src/db.tar.gz -C /tmp/bdb-src
  (
    cd /tmp/bdb-src/db-4.8.30.NC
    # These names collide with compiler builtins.
    grep -rl 'atomic_init' . | xargs perl -pi -e 's/\batomic_init\b/atomic_init_db/g'
    grep -rl '__atomic_compare_exchange' . | xargs perl -pi -e 's/\b__atomic_compare_exchange\b/__atomic_compare_exchange_db/g'
    cd build_unix
    ../dist/configure --enable-cxx --disable-shared --with-pic --prefix="$BDB_PREFIX" \
      --with-mutex=POSIX/pthreads/library CC=clang CXX=clang++ \
      CFLAGS="-O2 -Wno-error=implicit-function-declaration -Wno-error=implicit-int -Wno-error=int-conversion"
    make -j"$JOBS" libdb_cxx-4.8.a libdb-4.8.a
    make install_lib install_include
  )
fi
endstep

step "Configure"
export LIBTOOLIZE="$(brew --prefix libtool)/bin/glibtoolize"
autoreconf -fi
# Boost.System is header-only now, but configure still looks for its library.
BOOST_LIB="$(brew --prefix boost)/lib"
if ! ls "$BOOST_LIB"/libboost_system* >/dev/null 2>&1; then
  echo 'void boost_system_stub(void){}' | clang -x c - -c -o /tmp/boost_system_stub.o
  ar rcs "$BOOST_LIB/libboost_system.a" /tmp/boost_system_stub.o
fi
export PKG_CONFIG_PATH="$QT/lib/pkgconfig:$(brew --prefix libevent)/lib/pkgconfig:$(brew --prefix openssl@3)/lib/pkgconfig"
./configure \
  --disable-tests --disable-bench --with-gui=qt5 --with-qt-bindir="$QT/bin" \
  --with-boost="$(brew --prefix boost)" --with-boost-libdir="$BOOST_LIB" \
  --without-miniupnpc --without-natpmp \
  CXXFLAGS="-O2" \
  CPPFLAGS="-I$(brew --prefix openssl@3)/include -I$BDB_PREFIX/include -I$BREW/include" \
  LDFLAGS="-L$(brew --prefix openssl@3)/lib -L$BDB_PREFIX/lib -L$BREW/lib${QT_DIR:+ -Wl,-rpath,$QT_DIR/lib}"
endstep

step "Build"
make -j"$JOBS" ${MAKE_KEEP_GOING:+-k}
endstep

step "Pack $APP"
rm -rf "$APP" && make appbundle ${KEEP_SYMBOLS:+STRIP=true INSTALL_STRIP_PROGRAM="$PWD/build-aux/install-sh -c"}
PLIST="$APP/Contents/Info.plist"
plutil -replace LSMinimumSystemVersion -string "$MACOS_MIN" "$PLIST"
"$QT/bin/macdeployqt" "$APP" -verbose=1
# Qt's plugins still carry their Homebrew path as their own name.
while IFS= read -r f; do
  chmod u+w "$f"
  install_name_tool -id "@rpath/$(basename "$f")" "$f" 2>/dev/null
done < <(find "$APP/Contents/PlugIns" -name '*.dylib')
# macdeployqt doesn't follow the relative references between Homebrew's libraries
# (Boost and ICU use them), so add whatever those still need.
FRAMEWORKS="$APP/Contents/Frameworks"
added=1
while [ "$added" = 1 ]; do
  added=0
  for f in "$FRAMEWORKS"/*.dylib; do
    for ref in $(otool -L "$f" | awk 'NR>2 {print $1}' | grep -E "^(@|$BREW)" || true); do
      name="$(basename "$ref")"
      case "$ref" in *.framework/*) continue ;; esac
      if [ ! -f "$FRAMEWORKS/$name" ]; then
        echo "Adding $name for $(basename "$f")"
        src="$BREW/lib/$name"
        [ -f "$src" ] || src="$(find -L "$BREW/opt" -maxdepth 3 -path "*/lib/$name" 2>/dev/null | head -1)"
        cp -L "$src" "$FRAMEWORKS/$name" && chmod u+w "$FRAMEWORKS/$name"
        install_name_tool -id "@executable_path/../Frameworks/$name" "$FRAMEWORKS/$name" 2>/dev/null
        added=1
      fi
      case "$ref" in
        @executable_path/*) ;;
        *) install_name_tool -change "$ref" "@executable_path/../Frameworks/$name" "$f" 2>/dev/null ;;
      esac
    done
  done
done
# Changing library paths breaks signatures, and Apple silicon refuses to run
# unsigned code.  "-" is an ad-hoc signature: no Apple developer account needed,
# but macOS asks the user to approve the app the first time it is opened.
codesign --force --deep --sign - "$APP"
codesign --verify --deep --strict "$APP"
endstep

step "Check that nothing points outside the app"
bad=0
while IFS= read -r f; do
  file -b "$f" | grep -q Mach-O || continue
  if otool -L "$f" | tail -n +2 | grep -vE '^\s*(/usr/lib/|/System/|@)|:$'; then echo "^ in $f"; bad=1; fi
done < <(find "$APP" -type f)
[ "$bad" = 0 ]
endstep

step "Create $OUT"
rm -rf /tmp/dmgroot "$OUT" && mkdir /tmp/dmgroot
cp -R "$APP" /tmp/dmgroot/ && ln -s /Applications /tmp/dmgroot/Applications
hdiutil create -volname "NewYorkCoin Core" -srcfolder /tmp/dmgroot -format UDZO -ov "$OUT"
endstep

step "Start the app from the DMG, with Homebrew out of the way"
MNT=/tmp/nycmnt; DATA="$(mktemp -d)"; mkdir -p "$MNT"
hdiutil attach "$OUT" -mountpoint "$MNT" -nobrowse -readonly
moved=()
restore() {
  for d in "${moved[@]:-}"; do [ -n "$d" ] && sudo mv "$d.off" "$d"; done
  hdiutil detach "$MNT" -force || true
}
trap restore EXIT
if [ -n "${CI:-}" ]; then
  for d in "$BREW/opt" "$BREW/Cellar" ${QT_DIR:+"$QT_DIR"}; do sudo mv "$d" "$d.off"; moved+=("$d"); done
fi
rpc() { curl -s --user t:t --data "$1" http://127.0.0.1:27099/; }
# Open the app, create a wallet, and quit.  Arguments: a debugger to run it in, if any.
session() {
  rm -rf "$DATA" && mkdir "$DATA"
  "$@" "$MNT/$APP/Contents/MacOS/NewYorkCoin-Qt" -regtest -datadir="$DATA" -choosedatadir=0 \
    -server -rpcuser=t -rpcpassword=t -rpcport=27099 >/tmp/qt.log 2>&1 &
  local pid=$!
  for _ in $(seq 60); do
    rpc '{"method":"getnetworkinfo"}' | grep -o '"subversion":"[^"]*"' && break
    kill -0 "$pid" 2>/dev/null || break
    sleep 1
  done
  sleep 5 # let the window finish opening
  rpc '{"method":"createwallet","params":["test"]}' &&
    rpc '{"method":"getnewaddress","params":["","legacy"]}' | grep -q '"error":null' &&
    rpc '{"method":"stop"}'
  wait "$pid"
}
if ! session; then
  cat /tmp/qt.log; tail -20 "$DATA/regtest/debug.log" || true
  cat > /tmp/bt.c <<'EOF'
#include <execinfo.h>
#include <pthread.h>
#include <signal.h>
#include <stdio.h>
#include <unistd.h>
static void handler(int sig, siginfo_t* info, void* ctx) {
  void* frames[80]; char name[64] = "";
  pthread_getname_np(pthread_self(), name, sizeof(name));
  dprintf(2, "CRASH signal %d address %p thread '%s' main %d\n", sig, info->si_addr, name, pthread_main_np());
  backtrace_symbols_fd(frames, backtrace(frames, 80), 2);
  _exit(99);
}
__attribute__((constructor)) static void init(void) {
  static char stack[262144];
  stack_t ss = {.ss_sp = stack, .ss_size = sizeof(stack)};
  sigaltstack(&ss, 0);
  struct sigaction sa = {.sa_sigaction = handler, .sa_flags = SA_SIGINFO | SA_ONSTACK};
  sigaction(SIGSEGV, &sa, 0); sigaction(SIGBUS, &sa, 0); sigaction(SIGABRT, &sa, 0);
}
EOF
  clang -dynamiclib -o /tmp/bt.dylib /tmp/bt.c
  for n in 1 2 3 4; do
    echo "Trying again with a crash printer, $n:"
    session env DYLD_INSERT_LIBRARIES=/tmp/bt.dylib && echo "closed cleanly" || echo "exit status $?"
    grep -A80 "^CRASH" /tmp/qt.log | c++filt || true
  done
  sleep 20; ls -la ~/Library/Logs/DiagnosticReports /Library/Logs/DiagnosticReports || true
  exit 1
fi
endstep
echo "Built $OUT ($(uname -m), macOS $MACOS_MIN or newer)"
