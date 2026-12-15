# The base image is expected to contain
# /bin/opm (with a serve subcommand) and /bin/grpc_health_probe
#
# A vendor-maintained OLM registry, not the community quay.io/operator-framework/opm
# this used to float on. v4.20 carries operator-registry v1.56.0 (RHEL 9.6,
# amd64/arm64/ppc64le/s390x) and is old enough for every cluster that serves this
# catalog. The opm that *generates* content (Makefile OPM_RELEASE, v1.23.0) must stay
# at or below the version this base serves.
FROM registry.redhat.io/openshift4/ose-operator-registry-rhel9:v4.20@sha256:4852dcc26d6898df4f3478300843771f1fe694ac0c85c5ef8b014bb36308cca7

# Configure the entrypoint and command
ENTRYPOINT ["/bin/opm"]
CMD ["serve", "/configs", "--cache-dir=/tmp/cache"]

# Copy declarative config root into image at /configs and pre-populate serve cache
ADD marin3r /configs
RUN ["/bin/opm", "serve", "/configs", "--cache-dir=/tmp/cache", "--cache-only"]

# Set DC-specific label for the location of the DC root directory
# in the image
LABEL operators.operatorframework.io.index.configs.v1=/configs