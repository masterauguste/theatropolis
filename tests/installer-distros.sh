#!/bin/sh

set -eu

INSTALLER_SOURCE="${1:-./install.sh}"
TEST_DIRECTORY="$(mktemp -d)"
MOCK_BIN="$TEST_DIRECTORY/bin"
OS_RELEASE="$TEST_DIRECTORY/os-release"
INSTALLER="$TEST_DIRECTORY/install.sh"

cleanup() {
	rm -rf -- "$TEST_DIRECTORY"
}

fail() {
	printf 'installer distros test: %s\n' "$*" >&2
	exit 1
}

trap cleanup EXIT HUP INT TERM

mkdir -p "$MOCK_BIN"
sed \
	-e "s#INSTALL_LOCK_FILE=\"/run/theatropolis-installer.lock\"#INSTALL_LOCK_FILE=\"$TEST_DIRECTORY/installer.lock\"#" \
	-e "s#/etc/os-release#$OS_RELEASE#g" \
	-e "s#/usr/bin/setpriv#$MOCK_BIN/setpriv#g" \
	"$INSTALLER_SOURCE" >"$INSTALLER"
chmod +x "$INSTALLER"

# This text is written verbatim into the mock executable.
# shellcheck disable=SC2016
printf '%s\n' \
	'#!/bin/sh' \
	'if [ "${1:-}" = "-u" ]; then' \
	'	printf "0\n"' \
	'	exit 0' \
	'fi' \
	'exec /usr/bin/id "$@"' \
	>"$MOCK_BIN/id"
printf '%s\n' '#!/bin/sh' 'exit 0' >"$MOCK_BIN/flock"
printf '%s\n' '#!/bin/sh' 'exit 0' >"$MOCK_BIN/setpriv"
printf '%s\n' '#!/bin/sh' 'exit 0' >"$MOCK_BIN/systemctl"
printf '%s\n' '#!/bin/sh' 'exit 41' >"$MOCK_BIN/apt-get"
printf '%s\n' '#!/bin/sh' 'exit 42' >"$MOCK_BIN/dnf"
printf '%s\n' '#!/bin/sh' 'exit 43' >"$MOCK_BIN/pacman"
chmod +x \
	"$MOCK_BIN/id" \
	"$MOCK_BIN/flock" \
	"$MOCK_BIN/setpriv" \
	"$MOCK_BIN/systemctl" \
	"$MOCK_BIN/apt-get" \
	"$MOCK_BIN/dnf" \
	"$MOCK_BIN/pacman"

run_distro_case() {
	distro_id="$1"
	expected_status="$2"
	expected_text="$3"

	printf 'ID=%s\nVERSION_ID="10"\n' "$distro_id" >"$OS_RELEASE"

	set +e
	output="$(
		PATH="$MOCK_BIN:$PATH" sh "$INSTALLER" agent \
			--master master.example.com:443 \
			--token AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA 2>&1
	)"
	status="$?"
	set -e

	if [ "$status" -ne "$expected_status" ]; then
		fail "distro $distro_id: expected status $expected_status, got $status: $output"
	fi
	if [ -n "$expected_text" ] && ! printf '%s' "$output" | grep -Fq "$expected_text"; then
		fail "distro $distro_id: expected output containing '$expected_text', got: $output"
	fi
}

run_distro_case debian 41 ""
run_distro_case ubuntu 41 ""
run_distro_case almalinux 42 ""
run_distro_case centos 42 ""
run_distro_case rocky 42 ""
run_distro_case fedora 42 ""
run_distro_case arch 43 ""
run_distro_case alpine 1 "glibc and systemd"
run_distro_case unknownos 1 "unsupported Linux distribution"
