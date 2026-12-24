# KPA500 Host for Linux

Run a remote Host for the Elecraft KPA500 amplifier on a Linux computer and connect with [Elecraft KPA500 Remote for Windows](https://elecraft.com/pages/kpa1500-kpa500-kat500-remote-software). This independent Go service targets Remote v1.17 and amplifier firmware 1.33 or newer.

**Testing status** — The Windows client connected to the simulator on Ubuntu. Automated tests exercise the serial connection with a virtual device. Operation with a physical KPA500 remains unverified. Start with simulation.

The Host uses TCP 4626 and its own serial connection. You can run [KAT500 Host](https://github.com/kalendar/kat500-host) on the same computer at TCP 4627. Each service has its own login, settings, logs and restart controls. The amplifier Host never needs the tuner's serial port.

## Install on Linux

Use a trusted private network. The Remote protocol sends credentials in plain text and allows monitoring after a failed login. Restrict access to intended clients and keep TCP 4626 off the public internet.

### Online installation

On a systemd host with Bash, curl and sudo, run the following from a clean directory. The installer selects the AMD64, ARM64 or ARMv7 binary and verifies its SHA-256 checksum before running it.

```sh
curl -fsSL https://github.com/kalendar/kpa500-host/releases/latest/download/install.sh -o install.sh && sudo bash install.sh
```

### Offline installation

Download [kpa500-host-linux.tar.gz](https://github.com/kalendar/kpa500-host/releases/latest/download/kpa500-host-linux.tar.gz) from the [latest release](https://github.com/kalendar/kpa500-host/releases/latest) and transfer it to the Linux host. The archive includes the installer, checksums and all three binaries.

```sh
tar xzf kpa500-host-linux.tar.gz
cd kpa500-host
sha256sum -c SHA256SUMS && sudo bash install.sh
```

## Try the simulator

1. Enter `simulate` at the port selection prompt. No serial device is opened.
2. Choose the trusted LAN address of the server and TCP 4626. Keep the generated password or set a unique one. Save the login shown after confirmation.
3. In the Windows KPA500 Remote application choose **Connect**. Enter the Linux host address, port and login. If the same PC is hosting the real amplifier, use a separate client instance and verify the destination before trying any controls.
4. Confirm simulated serial 00000, 20m, Standby and zero output. Try changes to the band, mode, fan minimum, speaker and power. Compare with `kpa500 status`. The simulator does not generate RF or model amplifier physics.

## Hardware checkout

Keep the existing amplifier Host connected until the simulator passes. For initial setup, stop the Windows amplifier Host, move only the amplifier serial adapter to Linux and leave the tuner connected. Use the KPA500 RS-232 PC port. Have the amplifier on and in Standby with transmission disabled. Run `sudo kpa500 setup`, select the amplifier's stable /dev/serial/by-id path and verify its serial and firmware before confirming. Compare read-only status against the front panel first.

The Host samples power, SWR, voltage, current, temperature, mode, band, fan minimum, alarm speaker and faults. Controls include Standby/Operate, band, power, fault clear, fan minimum, speaker and local power meter hold. Only known messages from clients with a valid login can request changes. Serial writes receive a readback and are never automatically retried. A fresh fault check must pass for Operate. Serial loss ends client sessions. Reconnection never requests Operate, power-on or fault clearing. The amplifier's own power-up settings still apply. Remote power-on requires a responding KPA500 bootloader. The service does not control transmitter keying.

## Management

```sh
kpa500 status
kpa500 test
kpa500 version
sudo kpa500 logs
sudo kpa500 setup
sudo kpa500 restart
sudo kpa500 stop
sudo kpa500 start
sudo kpa500 update
sudo kpa500 uninstall
```

The installer creates `kpa500-host.service` and saves credentials in `/etc/kpa500-host.json`. Keep this file private. Release builds support `sudo kpa500 update`. Use `sudo bash install.sh --update` from a verified newer package to preserve settings. Local builds have online updates disabled. The systemd installer supports dialout and uucp serial groups, including Ubuntu and Arch-based Omarchy installations.

## Build and test

With Go 1.22 or later and Bash, run the following commands from the source tree.

```sh
go mod verify
go vet ./...
go test -race ./...
./build.sh
```

The build produces `dist/kpa500-host-linux.tar.gz` for amd64, arm64 and ARMv7. Only in a fresh disposable systemd VM, extract the package, enter the extracted directory and run `sudo python3 /path/to/tests/systemd.py --disposable-vm`. This test installs and removes system files and mounts a pseudo-terminal to emulate the serial adapter.

## References and license

The installer and server infrastructure are adapted from KAT500 Host v0.1.0 under the MIT license. See [LICENSE](https://github.com/kalendar/kpa500-host/blob/main/LICENSE) and [third-party notices](https://github.com/kalendar/kpa500-host/blob/main/deploy/THIRD-PARTY.txt). This project is independent of Elecraft and contains no Elecraft executables.

- [KPA500 Programmer's Reference](https://ftp.elecraft.com/KPA/Manuals%20Downloads/KPA500%20Programmers%20Ref.pdf)
- [KPA500 Remote guide](https://ftp.elecraft.com/KPA/Remote%20Software/KPA500-Remote.pdf)
- [N1KDO's protocol reference implementation](https://github.com/n1kdo/KPA500-remote)
