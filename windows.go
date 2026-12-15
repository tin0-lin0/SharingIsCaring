package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"sharingiscaring/internal/router"
	"slices"
	"strings"

	"golang.org/x/sys/windows"
)

const port = "38471"

// An exclusive lock prevents a second instance from recovering an active
// mapping. Windows releases it even if the owner is abruptly terminated.
func lockMapping(path string) (*os.File, error) {
	f, err := os.OpenFile(path+".lock", os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	if err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{}); err != nil {
		f.Close()
		return nil, fmt.Errorf("cannot check the router rule. Close any other sharing session and retry: %w", err)
	}
	return f, nil
}

// The app path is passed as data. Never interpolate it into PowerShell code.
func powershell(script string, input string) (string, error) {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return "", err
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	cmd := exec.Command(filepath.Join(dir, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", "$ErrorActionPreference='Stop'; "+script)
	cmd.Env = append(os.Environ(), "SIC_EXE="+exe)
	cmd.Stdin = strings.NewReader(input)
	var out, problem bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &problem
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%w %s", err, strings.TrimSpace(problem.String()))
	}
	return strings.TrimSpace(out.String()), nil
}

const ruleName = "SharingIsCaring-TCP-" + port
const lookup = `
$name='` + ruleName + `'
$rule=Get-NetFirewallRule -PolicyStore ActiveStore -Name $name -ErrorAction SilentlyContinue
`

func networkProfile(ip netip.Addr) (string, error) {
	if !validLocal(ip) {
		return "", errors.New("expected a local IPv4 or global IPv6 address")
	}
	name, err := powershell(`
$addr=Get-NetIPAddress -IPAddress '`+ip.String()+`' -AddressState Preferred
(Get-NetConnectionProfile -InterfaceIndex $addr.InterfaceIndex).NetworkCategory.ToString()
`, "")
	if err != nil {
		return "", err
	}
	switch name {
	case "Private", "Public":
		return name, nil
	case "DomainAuthenticated":
		return "Domain", nil
	}
	return "", errors.New("unknown network profile")
}

func copyText(text string) error {
	_, err := powershell("Set-Clipboard -Value ([Console]::In.ReadToEnd())", text)
	return err
}

func validLocal(ip netip.Addr) bool {
	return ip.Is4() && ip.IsGlobalUnicast() && ip.As4()[0] > 0 && ip.As4()[0] < 224 || ip.Is6() && router.Public(ip)
}

// Use a single rule for both candidate addresses so IPv4 fallback doesn't need
// a second UAC prompt. Only the successful routes keep a listening socket.
func firewallStatus(ips []netip.Addr, profile string) (bool, error) {
	result, err := powershell(lookup+`
if (!$rule) { exit }
$program=($rule | Get-NetFirewallApplicationFilter).Program
$p=$rule | Get-NetFirewallPortFilter
if ($rule.Enabled -eq 'True' -and $rule.Action -eq 'Allow' -and $rule.Direction -eq 'Inbound' -and
    $rule.Profile -eq '`+profile+`' -and $program -eq $env:SIC_EXE -and $p.Protocol -eq 'TCP' -and
    [string]$p.LocalPort -eq '`+port+`') { ($rule | Get-NetFirewallAddressFilter).LocalAddress }
`, "")
	if err != nil {
		return false, err
	}
	var configured []netip.Addr
	for _, value := range strings.Fields(result) {
		ip, err := netip.ParseAddr(value)
		if err != nil {
			return false, nil
		}
		configured = append(configured, ip)
	}
	return len(ips) == len(configured) && len(ips) > 0 && !slices.ContainsFunc(ips, func(ip netip.Addr) bool { return !slices.Contains(configured, ip) }), nil
}

func changeFirewall(ips []netip.Addr, profile string) error {
	args := "remove"
	var addrs []string
	if len(ips) > 2 {
		return errors.New("too many addresses")
	}
	for _, ip := range ips {
		actual, err := networkProfile(ip)
		if err != nil || actual != profile {
			return errors.New("address or Windows network profile changed")
		}
		addrs = append(addrs, ip.String())
	}
	if len(ips) > 0 {
		args = "apply " + profile + " " + strings.Join(addrs, " ")
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		// Profile comes from the fixed networkProfile allowlist. Addresses are
		// formatted from unzoned IP values, never passed through as raw arguments.
		_, err := powershell(`$child=Start-Process -FilePath $env:SIC_EXE -ArgumentList 'firewall `+args+`' -Verb RunAs -Wait -PassThru; exit $child.ExitCode`, "")
		return err
	}
	script := `
$name='` + ruleName + `'
$old=Get-NetFirewallRule -Name $name -PolicyStore PersistentStore -ErrorAction SilentlyContinue
if ($old) { $old | Remove-NetFirewallRule }
`
	if len(ips) > 0 {
		script += `
New-NetFirewallRule -Name $name -DisplayName 'SharingIsCaring (TCP ` + port + `)' -Direction Inbound -Action Allow -Profile ` + profile + ` -LocalAddress @('` + strings.Join(addrs, "','") + `') -Program $env:SIC_EXE -Protocol TCP -LocalPort ` + port + ` -Enabled True -PolicyStore PersistentStore | Out-Null
`
	}
	_, err := powershell(script, "")
	return err
}

func setup(in *bufio.Reader, ips []netip.Addr) (string, error) {
	if len(ips) == 0 {
		return "", errors.New("no eligible addresses")
	}
	fmt.Println("\n" + ui.section("Windows Firewall"))
	fmt.Print(ui.pending("Checking inbound access"))
	profile, err := networkProfile(ips[0])
	options := []string{ui.key("M", "Manage manually"), ui.key("Enter", "Cancel")}
	if err == nil {
		ok, _ := firewallStatus(ips, profile)
		fmt.Print(ui.clear())
		if ok {
			fmt.Println(ui.ok(profile + " rule configured"))
			return profile + " rule configured", nil
		}
		exe, _ := os.Executable()
		fmt.Println(ui.field("Profile", profile+"   "+ui.paint(sky, "Inbound TCP "+port)))
		for _, ip := range ips {
			fmt.Println(ui.field(family(ip), ui.paint(sky, ip.String())))
		}
		fmt.Println(ui.field("Only for", exe))
		options = append([]string{ui.key("Y", "Set up with UAC")}, options...)
	} else {
		fmt.Print(ui.clear())
		fmt.Println(ui.warn("Unknown network profile. Automatic firewall setup unavailable."))
	}
	choice, readErr := ask(in, ui.prompt(options...))
	if readErr != nil {
		return "", readErr
	}
	if strings.EqualFold(choice, "m") {
		return "Firewall managed manually", nil
	}
	if err != nil || (!strings.EqualFold(choice, "y") && !strings.EqualFold(choice, "yes")) {
		return "", errors.New("setup cancelled")
	}
	if err := changeFirewall(ips, profile); err != nil {
		return "", fmt.Errorf("firewall setup failed or declined: %w", err)
	}
	if ok, _ := firewallStatus(ips, profile); !ok {
		return "", errors.New("could not verify firewall rule. Check firewall status or Windows network policy")
	}
	fmt.Println(ui.ok(profile + " rule configured"))
	return profile + " rule configured", nil
}

func firewallCommand(args []string) error {
	if len(args) == 3 || len(args) == 4 {
		if args[0] == "apply" {
			var ips []netip.Addr
			for _, raw := range args[2:] {
				ip, err := netip.ParseAddr(raw)
				if err != nil || !validLocal(ip) {
					return errors.New("invalid address")
				}
				ips = append(ips, ip)
			}
			return changeFirewall(ips, args[1])
		}
	}
	if len(args) == 1 {
		switch args[0] {
		case "status":
			status, err := powershell(lookup+`
if (!$rule) { 'missing'; exit }
$rule | Format-List Enabled,Direction,Action,Profile
$rule | Get-NetFirewallApplicationFilter | Format-List Program
$rule | Get-NetFirewallPortFilter | Format-List Protocol,LocalPort
$rule | Get-NetFirewallAddressFilter | Format-List LocalAddress
`, "")
			if err == nil {
				fmt.Println("TCP "+port+" rule:", status)
			}
			return err
		case "remove":
			return changeFirewall(nil, "")
		case "install", "repair":
			n, err := chooseNetwork(bufio.NewReader(os.Stdin))
			if err != nil {
				return err
			}
			ips := n.candidates()
			if len(ips) == 0 {
				return errors.New("no usable addresses")
			}
			profile, err := networkProfile(ips[0])
			if err != nil {
				return err
			}
			fmt.Printf("  %s profile / TCP %s on %v\n", profile, port, ips)
			return changeFirewall(ips, profile)
		}
	}
	return errors.New("usage: SharingIsCaring firewall status | install | repair | remove")
}
