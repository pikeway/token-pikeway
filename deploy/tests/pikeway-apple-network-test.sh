#!/usr/bin/env bash
set -euo pipefail

# pikeway-apple-network-test.sh checks subnet arguments and mismatch rejection
# using shell functions only, without invoking Apple Container or modifying networks.

TEST_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
source "${TEST_DIR}/../pikeway/apple-network.sh"
NETWORK_NAME=fixture-network
STACK_LABEL_KEY=org.tokenrouter.stack
STACK_LABEL_VALUE=apple-container
SUBNET=""
EXISTS=false
EXISTING_SUBNET=10.88.0.0/24
OWNED=false
ARGS=""
read_env_value() { printf '%s' "${SUBNET}"; }
resource_exists() { [[ "${EXISTS}" == true ]]; }
assert_resource_owned() { OWNED=true; }
inspect_resource() { printf '{}'; }
plutil() { printf '%s' "${EXISTING_SUBNET}"; }
info() { :; }
die() { printf '%s\n' "$*" >&2; exit 1; }
container() { ARGS="$*"; }
pikeway_ensure_apple_network
[[ "${ARGS}" != *--subnet* ]]
SUBNET=10.88.0.0/24
pikeway_ensure_apple_network
[[ "${ARGS}" == *"--subnet 10.88.0.0/24 fixture-network"* ]]
EXISTS=true
ARGS=""
pikeway_ensure_apple_network
[[ "${OWNED}" == true && -z "${ARGS}" ]]
SUBNET=10.89.0.0/24
if (pikeway_ensure_apple_network) >/dev/null 2>&1; then
    printf 'subnet mismatch was accepted\n' >&2
    exit 1
fi
printf 'Pikeway Apple network tests passed.\n'
