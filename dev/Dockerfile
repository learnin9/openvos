FROM debian:trixie-slim

RUN apt-get -o Acquire::Retries=3 update && \
    apt-get -o Acquire::Retries=3 install -y --no-install-recommends \
        build-essential bison flex gperf pkg-config python3 \
        default-libmysqlclient-dev libcurl4-openssl-dev libevent-dev \
        libglib2.0-dev libhiredis-dev libiptc-dev libjson-glib-dev \
        libjwt-dev libncurses-dev libopus-dev libpcap-dev libpcre2-dev \
        libssl-dev libwebsockets-dev zlib1g-dev

WORKDIR /build

ARG JOBS=8
COPY opensips/ opensips/
RUN make -s -C opensips -j"$JOBS" FASTER=1 opensips modules \
    module="signaling sl tm rr maxfwd sipmsgops mi_datagram usrloc registrar dialog rtpengine auth auth_db db_mysql permissions drouting acc rest_client"

COPY rtpengine/ rtpengine/
# Windows 检出不保留脚本的执行位，仅在镜像中恢复构建工具。
RUN cd rtpengine && \
    chmod +x utils/gen-*-flags utils/const_str_hash utils/build_test_wrapper && \
    make -s -C daemon -j"$JOBS" with_transcoding=no without_nftables=yes rtpengine && \
    make -s -C t -j"$JOBS" with_transcoding=no unit-tests

USER 1000:1000
