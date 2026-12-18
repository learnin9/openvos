#!/bin/bash
set -euo pipefail
if ! make -s -C /build/rtpengine/t with_transcoding=no unit-tests > /tmp/rtp.log 2>&1; then
    tail -50 /tmp/rtp.log
    exit 1
fi
grep 'test .*: succeeded' /tmp/rtp.log
cd /tmp
cat > libtap.tar.gz
echo "35221d86b65b8f23be45e8b796172566883f3ce8e04dd55130c7d9500ead288b  libtap.tar.gz" | sha256sum -c -
mkdir tap
tar xf libtap.tar.gz --strip-components=1 -C tap
make -s -C tap CFLAGS="-O1 -fPIE -fPIC" libtap.a
cp -r /src opensips
cd opensips
cp Makefile.conf.template Makefile.conf
echo 'DEFS+= -I/tmp/tap -DUNIT_TESTS -fPIE -fPIC' >> Makefile.conf
echo 'LIBS+= -L/tmp/tap' >> Makefile.conf
make -s -j8 FASTER=1 module=rtpengine opensips modules
for module in core rtpengine; do
    if ! make -s test module="$module" > "$module.log" 2>&1; then
        tail -50 "$module.log"
        exit 1
    fi
    echo "OpenSIPS $module"
    grep '^1\.\.' "$module.log"
done
