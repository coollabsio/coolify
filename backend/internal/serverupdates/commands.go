package serverupdates

// The commands of App\Actions\Server\CheckUpdates. The PHP class tells why each one is as it is.
const (
	dnfUpgrades        = `LANG=C dnf repoquery -q --refresh --upgrades --latest-limit 1 --qf "%{name} %{arch} %{evr} %{repoid}\n"`
	aptSimulate        = `LANG=C apt-get -s --with-new-pkgs upgrade 2>/dev/null`
	aptSimulatePhased  = `LANG=C apt-get -s --with-new-pkgs -o APT::Get::Always-Include-Phased-Updates=true upgrade 2>/dev/null`
	aptHeld            = `apt-mark showhold 2>/dev/null`
	apkSimulate        = `LANG=C apk upgrade -s 2>/dev/null`
	rpmInstalled       = `rpm -qa --qf "%{NAME} %{ARCH} %{VERSION}-%{RELEASE}\n"`
	pacmanCheck        = `sh -c 'if command -v checkupdates >/dev/null 2>&1 && command -v fakeroot >/dev/null 2>&1; then checkupdates; rc=$?; if [ $rc -eq 2 ]; then exit 0; fi; exit $rc; fi; db=$(mktemp -d) || exit 1; chmod 755 "$db"; ln -s /var/lib/pacman/local "$db/local"; if ! LANG=C pacman -Sy --dbpath "$db" --logfile /dev/null >/dev/null; then rm -rf "$db"; exit 1; fi; pacman -Qu --dbpath "$db" 2>/dev/null; rm -rf "$db"; exit 0'`
	dnfSecurity        = `sh -c 'LANG=C dnf updateinfo list --security -q 2>/dev/null; exit 0'`
	zypperSecurity     = `sh -c 'LANG=C zypper -n -x patch --dry-run --category security 2>/dev/null; exit 0'`
	rebootCheck        = `sh -c 'if [ -f /var/run/reboot-required ]; then echo REBOOT=yes; exit 0; fi; if command -v needrestart >/dev/null 2>&1; then k=$(needrestart -b 2>/dev/null | sed -n "s/^NEEDRESTART-KSTA: *//p"); case "$k" in 2|3) echo REBOOT=yes; exit 0;; 1) echo REBOOT=no; exit 0;; esac; fi; if command -v dnf >/dev/null 2>&1; then o=$(LANG=C dnf needs-restarting -r 2>/dev/null); case "$o" in *"Reboot is required"*) echo REBOOT=yes; exit 0;; *"should not be necessary"*) echo REBOOT=no; exit 0;; esac; fi; if command -v zypper >/dev/null 2>&1; then zypper -q needs-rebooting >/dev/null 2>&1; rc=$?; if [ $rc -eq 102 ]; then echo REBOOT=yes; exit 0; fi; if [ $rc -eq 0 ]; then echo REBOOT=no; exit 0; fi; fi; if [ -d /var/lib/dpkg ]; then echo REBOOT=no; exit 0; fi; echo REBOOT=unknown'`
	amazonLinuxRelease = `sh -c 'echo "CURRENT|$(rpm -q --qf "%{VERSION}" system-release 2>/dev/null)"; echo "LATEST|$(LANG=C dnf -q --releasever=latest repoquery --latest-limit 1 --qf "%{version}" system-release 2>/dev/null | tail -n 1)"; exit 0'`
	kernelsCommand     = `sh -c 'echo "RUNNING|$(uname -r)"; if command -v dpkg-query >/dev/null 2>&1; then dpkg-query -W -f="\${db:Status-Abbrev}|\${Package}|\${Version}\n" "linux-image-[0-9]*" 2>/dev/null | sed -n "s/^ii *|/KERNEL|/p"; fi; if command -v rpm >/dev/null 2>&1; then rpm -q --qf "KERNEL|%{NAME}|%{VERSION}-%{RELEASE}|%{ARCH}\n" kernel-core kernel kernel-uek-core 2>/dev/null | grep "^KERNEL|"; rpm -qa --qf "KERNEL|%{NAME}|%{VERSION}-%{RELEASE}|%{ARCH}\n" "kernel6.[0-9]" "kernel6.[0-9][0-9]" 2>/dev/null; fi; if command -v grubby >/dev/null 2>&1; then b=$(grubby --default-kernel 2>/dev/null); case "$b" in */vmlinuz-*) echo "BOOT|${b##*/vmlinuz-}";; esac; elif [ -f /etc/default/grub ]; then d=$(cat /etc/default/grub /etc/default/grub.d/*.cfg 2>/dev/null | sed -n "s/^[[:space:]]*GRUB_DEFAULT=//p" | tail -n 1 | tr -d "\042\047"); if [ "$d" = saved ]; then d=$(grub-editenv list 2>/dev/null | sed -n "s/^saved_entry=//p"); fi; case "$d" in ""|0) echo "BOOT|newest";; *) r=$(printf "%s\n" "$d" | sed -n -e "s/.*with Linux \([^ ]*\).*/\1/p" -e "s/.*gnulinux-\([0-9][^>]*\)-\(advanced\|recovery\)-.*/\1/p" | head -n 1); if [ -n "$r" ]; then echo "BOOT|$r"; fi;; esac; fi; exit 0'`

	// The last run of the automatic security updates, from CheckAutomaticSecurityUpdatesRun.
	aptLastRun = `sh -c 'f=/var/log/unattended-upgrades/unattended-upgrades.log; if [ -f $f ]; then tail -n 2000 $f | tac | sed "/Starting unattended upgrades script/q" | tac; fi; exit 0'`
	dnfLastRun = `sh -c 't=dnf-automatic.service; if [ -e /usr/lib/systemd/system/dnf5-automatic.service ]; then t=dnf5-automatic.service; fi; s=$(systemctl show -p ExecMainStartTimestamp --value $t); if [ -z "$s" ]; then exit 0; fi; e=$(systemctl show -p ExecMainExitTimestamp --value $t); r=$(systemctl show -p Result --value $t); echo "RUN=$s"; echo "STATE=$(systemctl show -p ActiveState --value $t)"; echo "RESULT=$r"; ss=$(date -d "$s" +%s); ee=$(date +%s); if [ -n "$e" ]; then ee=$(date -d "$e" +%s); if [ "$ee" -ge "$ss" ]; then echo FINISHED=yes; fi; fi; rpm -qa --qf "%{INSTALLTIME} %{NAME}\n" 2>/dev/null | awk -v s="$ss" -v e="$ee" "\$1 >= s && \$1 <= e + 60 { print \"PKG=\" \$2 }"; if [ "$r" != success ]; then journalctl -u $t -n 5 --no-pager -o cat 2>/dev/null | sed "s/^/ERROR=/"; fi; exit 0'`
)

// risk is one entry of CheckUpdates::RISKY_PACKAGES.
type risk struct {
	name     string
	patterns []string
}

var riskyPackages = map[string][]risk{
	"apt": {
		{"docker", []string{"docker-ce", "docker-ce-cli", "docker-ce-rootless-extras", "docker-buildx-plugin", "docker-compose-plugin", "containerd.io", "containerd", "runc", "docker.io"}},
		{"kernel", []string{"linux-image-*", "linux-modules-*", "linux-generic*", "linux-virtual*", "linux-aws*", "linux-azure*", "linux-gcp*", "linux-oracle*", "linux-kvm*", "linux-raspi*"}},
		{"system", []string{"libc6", "libc-bin", "systemd", "systemd-sysv", "libsystemd0", "udev", "dbus", "openssh-server", "openssh-sftp-server"}},
	},
	"dnf": {
		{"docker", []string{"docker-ce", "docker-ce-cli", "docker-ce-rootless-extras", "docker-buildx-plugin", "docker-compose-plugin", "containerd.io", "containerd", "runc", "moby-engine", "docker"}},
		{"kernel", []string{"kernel", "kernel-core", "kernel-modules", "kernel-modules-core", "kernel-modules-extra", "kernel-uek", "kernel-uek-core", "kernel-uek-modules", "kernel6.[0-9]", "kernel6.[0-9][0-9]"}},
		{"system", []string{"glibc", "glibc-common", "glibc-langpack-*", "systemd", "systemd-libs", "systemd-udev", "dbus", "dbus-broker", "openssh-server"}},
	},
	"zypper": {
		{"docker", []string{"docker", "docker-ce", "containerd", "runc", "docker-compose", "docker-buildx"}},
		{"kernel", []string{"kernel-default", "kernel-default-base", "kernel-azure", "kernel-kvmsmall"}},
		{"system", []string{"glibc", "systemd", "libsystemd0", "udev", "dbus-1", "openssh", "openssh-server"}},
	},
	"pacman": {
		{"docker", []string{"docker", "containerd", "runc", "docker-compose", "docker-buildx"}},
		{"kernel", []string{"linux", "linux-lts", "linux-zen", "linux-hardened"}},
		{"system", []string{"glibc", "systemd", "systemd-libs", "dbus", "openssh"}},
	},
	"apk": {
		{"docker", []string{"docker", "docker-engine", "docker-cli", "docker-openrc", "docker-cli-compose", "docker-cli-buildx", "containerd", "runc"}},
		{"kernel", []string{"linux-lts", "linux-virt", "linux-edge"}},
		{"system", []string{"musl", "openrc", "openssh", "openssh-server"}},
	},
}
