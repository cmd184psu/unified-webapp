# agentflow worker image (AF-12 prototype, owner-approved 2026-11-19).
# Tools only; secrets are never baked in. Each task mounts its worktree at /work.
# Builds for arm64 (Mac/Colima) and amd64 (typical Linux host): TARGETARCH is set by buildx.
#   docker buildx build --load -t agentflow-worker:0.1 --build-arg GHIDRA_URL=<Ghidra 12.2 zip URL> .
FROM ubuntu:24.04
ARG TARGETARCH
ENV DEBIAN_FRONTEND=noninteractive LANG=C.UTF-8
RUN apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates curl git unzip xz-utils tmux openjdk-25-jdk-headless python3 nodejs npm \
      libicu74 rsync && rm -rf /var/lib/apt/lists/* && \
    ln -s /usr/lib/jvm/java-25-openjdk-${TARGETARCH} /usr/lib/jvm/java-25
# Go (go.mod asks for >=1.22); Go names the arches amd64/arm64 like Docker does.
ARG GO_VERSION=1.27.1
RUN curl -fsSL https://go.dev/dl/go${GO_VERSION}.linux-${TARGETARCH}.tar.gz | tar -C /usr/local -xz
# .NET 8 SDK (OpenCiv3 targets net8.0); the install script detects the arch.
RUN curl -fsSL https://dot.net/v1/dotnet-install.sh -o /tmp/di.sh && bash /tmp/di.sh --channel 8.0 --install-dir /usr/local/dotnet && rm /tmp/di.sh
# Ghidra 12.2 (headless only; needs JDK 25)
ARG GHIDRA_URL
RUN curl -fsSL "$GHIDRA_URL" -o /tmp/g.zip && unzip -q /tmp/g.zip -d /opt && mv /opt/ghidra_* /opt/ghidra && rm /tmp/g.zip
# The release ships linux_x86_64 natives only: on arm64 build the decompiler from the bundled C++ source.
RUN if [ "$TARGETARCH" = "arm64" ]; then \
      apt-get update && apt-get install -y --no-install-recommends g++ make bison flex zlib1g-dev && \
      cd /opt/ghidra/Ghidra/Features/Decompiler/src/decompile/cpp && make -j6 ARCH_TYPE= ghidra_opt && \
      mkdir -p ../../../os/linux_arm_64 && cp ghidra_opt ../../../os/linux_arm_64/decompile && make clean >/dev/null && \
      apt-get purge -y g++ make bison flex && apt-get autoremove -y && rm -rf /var/lib/apt/lists/*; \
    fi
ENV PATH=/usr/local/go/bin:/usr/local/dotnet:/opt/ghidra/support:$PATH \
    DOTNET_ROOT=/usr/local/dotnet DOTNET_CLI_TELEMETRY_OPTOUT=1 DOTNET_NOLOGO=1 \
    JAVA_HOME=/usr/lib/jvm/java-25
# ubuntu:24.04 already has user "ubuntu" (uid 1000). On Linux hosts agentflow runs
# containers with --user <host uid>:<host gid> so bind-mounted files keep the right owner.
USER ubuntu
WORKDIR /work
