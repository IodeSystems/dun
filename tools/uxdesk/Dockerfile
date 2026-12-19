# bin/ux-desk's isolation container: the room a desk walk happens in.
#
# Only the environment is baked in: Debian, its Chromium, Node (the walk
# driver), git (the project is a repository) and fonts. dun, dun-acp, the
# stub and the desk are built from the checkout by bin/ux-desk and mounted
# read-only at /opt/dun when the container runs, so the image does not
# change when the code does and every walk runs what the checkout is.
#
# Reproducible: the base image is pinned by digest and apt reads a fixed
# snapshot of the Debian archive (SNAPSHOT), so the same Dockerfile gives
# the same packages. bin/ux-desk tags the image by this file's hash.
#
# It runs with --network none: nothing in it reaches the internet, the
# host's dund or the host's gateway. Everything talks over its loopback.
FROM debian:trixie-slim@sha256:353279db7fe205451ab3aaf24621c31ce51c344b72fc8a1e9e8003dc03833747

ARG SNAPSHOT=20261215T000000Z
RUN printf 'Types: deb\nURIs: http://snapshot.debian.org/archive/debian/%s\nSuites: trixie trixie-updates\nComponents: main\nSigned-By: /usr/share/keyrings/debian-archive-keyring.gpg\n\nTypes: deb\nURIs: http://snapshot.debian.org/archive/debian-security/%s\nSuites: trixie-security\nComponents: main\nSigned-By: /usr/share/keyrings/debian-archive-keyring.gpg\n' \
      "$SNAPSHOT" "$SNAPSHOT" >/etc/apt/sources.list.d/debian.sources \
 && apt-get -o Acquire::Check-Valid-Until=false update \
 && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      chromium nodejs git ca-certificates \
      fonts-dejavu-core fonts-liberation2 fonts-noto-core fonts-noto-color-emoji \
 && rm -rf /var/lib/apt/lists/*

# The person: Sam, an ordinary account with a home of its own.
RUN useradd -m -u 1000 -s /bin/bash sam
USER sam
WORKDIR /home/sam
ENV LANG=C.UTF-8 TZ=UTC
