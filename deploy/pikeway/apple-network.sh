#!/usr/bin/env bash

# apple-network.sh configures optional Apple network subnets without replacing
# existing networks or changing the owning stack's resource labels.

pikeway_ensure_apple_network() {
    local subnet existing_subnet
    local -a network_args
    subnet="$(read_env_value APPLE_CONTAINER_NETWORK_SUBNET)"
    if resource_exists network "${NETWORK_NAME}"; then
        assert_resource_owned network "${NETWORK_NAME}"
        if [[ -n "${subnet}" ]]; then
            existing_subnet="$(inspect_resource network "${NETWORK_NAME}" | plutil -extract 0.configuration.ipv4Subnet raw -o - -)" || die "Unable to read the IPv4 subnet for ${NETWORK_NAME}."
            [[ "${existing_subnet}" == "${subnet}" ]] || die "Existing network subnet '${existing_subnet}' differs from APPLE_CONTAINER_NETWORK_SUBNET '${subnet}'. Reconfigure the network explicitly while preserving its volumes."
        fi
        return
    fi
    info "Creating network ${NETWORK_NAME}..."
    network_args=(--label "${STACK_LABEL_KEY}=${STACK_LABEL_VALUE}")
    if [[ -n "${subnet}" ]]; then
        network_args+=(--subnet "${subnet}")
    fi
    container network create "${network_args[@]}" "${NETWORK_NAME}" >/dev/null
}
