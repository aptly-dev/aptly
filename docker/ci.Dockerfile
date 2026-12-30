FROM debian:trixie-slim

RUN echo 'deb http://deb.debian.org/debian trixie-backports main' > /etc/apt/sources.list.d/backports.list && \
    export DEBIAN_FRONTEND=noninteractive && \
    apt-get update -y && apt-get full-upgrade -y && apt-get install -y --no-install-recommends curl gnupg bzip2 xz-utils ca-certificates vim procps \
        golang-1.26 golang-1.26-go golang-1.26-src \
        make git python3 python3-requests-unixsocket python3-termcolor python3-swiftclient python3-boto3 python3-azure-storage \
        g++ python3-etcd3 python3-plyvel graphviz devscripts sudo dh-golang binutils-i686-linux-gnu binutils-aarch64-linux-gnu \
        binutils-arm-linux-gnueabihf bash-completion zip ruby-dev ronn lintian npm \
        libc6-dev-i386-cross libc6-dev-armhf-cross libc6-dev-arm64-cross \
        gcc-i686-linux-gnu gcc-arm-linux-gnueabihf gcc-aarch64-linux-gnu \
        faketime dput-ng flake8 && \
    apt-get clean && rm -rf /var/lib/apt/lists/* && \
    ln -sf /usr/lib/go-1.26/bin/go /usr/local/bin/go && \
    ln -sf /usr/lib/go-1.26/bin/gofmt /usr/local/bin/gofmt

RUN useradd -m --shell /bin/bash --home-dir /var/lib/aptly aptly
RUN sed -i 's/#force_color_prompt=yes/force_color_prompt=yes/' /var/lib/aptly/.bashrc

RUN mkdir /work
WORKDIR /work/src
RUN chown aptly /work

# install test dependencies
RUN cd /var/lib/aptly; git clone https://github.com/aptly-dev/aptly-fixture-db.git
RUN cd /var/lib/aptly; git clone https://github.com/aptly-dev/aptly-fixture-pool.git
RUN cd /var/lib/aptly; curl -O http://repo.aptly.info/system-tests/etcd.db.xz && xz -d etcd.db.xz
RUN echo "aptly ALL=(ALL) NOPASSWD: ALL" > /etc/sudoers.d/aptly
ADD system/t13_etcd/install-etcd.sh /src/
RUN /src/install-etcd.sh
RUN rm -rf /src
RUN npm install -g azurite

# Go module cache with the modules of aptly, golangci-lint and swag (GOMODCACHE in system/docker-wrapper).
# Only downloaded and unpacked, nothing is built here. Each tool uses its own go.mod,
# so the versions match "go install tool@version" in the Makefile.
ARG GOLANGCI_LINT_VERSION
COPY go.mod go.sum /tmp/gomod/
RUN export GOMODCACHE=/var/lib/gomodcache GOFLAGS=-modcacherw GOPATH=/tmp/gopath && \
    cd /tmp/gomod && go mod download all && \
    for tool in github.com/swaggo/swag@latest github.com/golangci/golangci-lint/v2@$GOLANGCI_LINT_VERSION; do \
        rm -rf /tmp/tool && mkdir /tmp/tool && cd /tmp/tool && \
        cp "$(go mod download -json "$tool" | sed -n 's/^\t"GoMod": "\(.*\)",$/\1/p')" go.mod && chmod u+w go.mod && \
        go mod download all || exit 1; \
    done && \
    chmod -R a+rwX /var/lib/gomodcache && \
    rm -rf /tmp/gomod /tmp/tool /tmp/gopath
