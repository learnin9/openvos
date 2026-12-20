FROM openvos-apt:trixie

# 数据目录只在一次性测试容器的 tmpfs 中初始化。
USER root
RUN apt-get update && apt-get install -y --no-install-recommends \
    mariadb-server-core mariadb-client openssl fonts-droid-fallback fonts-dejavu-core sngrep util-linux
