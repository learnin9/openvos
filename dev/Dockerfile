FROM debian:trixie-slim

# 容器只验证用户态转发，不安装宿主机的 DKMS 和录音服务。
RUN apt-get update && \
    apt-get install -y --no-install-recommends ca-certificates curl && \
    curl -fsSL --retry 3 https://apt.opensips.org/opensips-org.gpg \
        -o /usr/share/keyrings/opensips-org.gpg && \
    echo "deb [signed-by=/usr/share/keyrings/opensips-org.gpg] https://apt.opensips.org trixie 4.0-releases" \
        > /etc/apt/sources.list.d/opensips.list && \
    apt-get update -o APT::Update::Error-Mode=any && \
    apt-get install -y --no-install-recommends opensips opensips-auth-modules \
        opensips-mysql-module opensips-mysql-dbschema opensips-restclient-module \
        rtpengine-daemon python3

USER 1000:1000
