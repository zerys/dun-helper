package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUpstreamVersionsAreLocalMigrationSources(t *testing.T) {
	for _, raw := range []string{"1.1.5", "1.1.6", "1.1.7"} {
		v, err := parseUpgradeVersionOutput("dun " + raw)
		if err != nil || !v.upstream || v.tag() != "v"+raw {
			t.Fatalf("upstream version %q: %v, %v", raw, v, err)
		}
		amd64, arm64 := upstreamUpgradeHashes["amd64"][raw], upstreamUpgradeHashes["arm64"][raw]
		if !validUpgradeSHA256(amd64) || !validUpgradeSHA256(arm64) || amd64 == arm64 {
			t.Fatalf("upstream %s must have distinct release checksums for both architectures", raw)
		}
		if fromBackup, err := parseUpgradeBackupVersion(v.tag()); err != nil || fromBackup != v {
			t.Fatalf("backup tag %q: %v, %v", v.tag(), fromBackup, err)
		}
		if _, err := parseUpgradeVersion(v.tag()); err == nil {
			t.Fatal("bare upstream tag accepted as a remote upgrade")
		}
		if v.compare(mustUpgradeVersion(t, "1.1.7-helper.1-rc.1")) >= 0 {
			t.Fatal("candidate not newer than the upstream migration source")
		}
	}
	for _, raw := range []string{"dun 1.1.8", "dun-helper 1.1.7", "dun v1.1.7", "dun 1.1.7+custom"} {
		if _, err := parseUpgradeVersionOutput(raw); err == nil {
			t.Fatalf("unexpected upstream executable output %q accepted", raw)
		}
	}
}

func TestUpstream117MigrationPreservesSS(t *testing.T) {
	const state = `{"ss":{"port":23456,"pub_port":45678,"method":"2022-blake3-aes-128-gcm","password":"AAECAwQFBgcICQoLDA0ODw=="}}`
	st, err := decodeState([]byte(state))
	if err != nil || st.SS == nil {
		t.Fatal("cannot read upstream SS state")
	}
	for _, raw := range []string{"1.1.5", "1.1.6", "1.1.7"} {
		v, _ := parseUpstreamVersion(raw)
		if (checkSSRollback(st, v) == nil) != (raw == "1.1.7") {
			t.Fatalf("unexpected SS migration source compatibility for %s", raw)
		}
	}
	// Match the complete upstream single-password config, including route order and local port.
	expected := fmt.Sprintf(`{
		"log":{"level":"warn","timestamp":true},
		"inbounds":[{"type":"shadowsocks","tag":"ss2022","listen":%q,"listen_port":23456,
			"method":"2022-blake3-aes-128-gcm","password":"AAECAwQFBgcICQoLDA0ODw=="}],
		"outbounds":[{"type":"direct","tag":"direct"}],
		"route":{"rules":[{"action":"sniff"},{"protocol":"bittorrent","action":"reject"},{"ip_is_private":true,"action":"reject"}]}
	}`, listenAll())
	got, n, err := marshalSBConfig(st, nil, time.Time{})
	if err != nil || n != 1 || !sameUpstreamConfig(strings.NewReader(expected), bytes.NewReader(got)) {
		t.Fatal("migration would change the upstream SS configuration")
	}
	changed := strings.Replace(expected, "AAECAwQF", "AQECAwQF", 1)
	if sameUpstreamConfig(strings.NewReader(changed), bytes.NewReader(got)) {
		t.Fatal("accepted a different SS password")
	}
	ours := func(port int) string {
		if port != 23456 {
			t.Fatalf("checked public port instead of the local listener: %d", port)
		}
		return "ours"
	}
	missing := func(int) string { return "" }
	if !upstreamMigrationListenersReady(st, ours, ours) ||
		upstreamMigrationListenersReady(st, missing, ours) ||
		upstreamMigrationListenersReady(st, ours, missing) {
		t.Fatal("SS migration must require both TCP and UDP listeners")
	}
}

func TestMigrationPreservesConfigAndCanRestoreOriginalOnFailure(t *testing.T) {
	for _, raw := range []string{"1.1.5", "1.1.6", "1.1.7"} {
		t.Run(raw, func(t *testing.T) {
			current, _ := parseUpstreamVersion(raw)
			testMigrationSwitch(t, current)
		})
	}
}

func testMigrationSwitch(t *testing.T, current upgradeVersion) {
	for _, failure := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "restart failure"}[failure], func(t *testing.T) {
			u, data, calls := testDunUpdater(t)
			u.current = func() (upgradeVersion, error) {
				content, err := os.ReadFile(u.backups.Binary)
				if err != nil {
					return upgradeVersion{}, err
				}
				return parseUpgradeBackupVersion("v" + string(content))
			}
			if err := os.WriteFile(u.backups.Binary, []byte(current.String()), 0700); err != nil {
				t.Fatal(err)
			}
			if failure {
				u.restart = func() error {
					*calls++
					if *calls == 1 {
						return errors.New("test restart failure")
					}
					return nil
				}
			}
			next := mustUpgradeVersion(t, "1.1.7-helper.1-rc.1")
			stage := testUpgradeStage(t, u.backups, next.String())
			err := u.switchBinary(stage, next, current, currentUpgradeManifest(next.String()))
			assertUpgradeFile(t, data, `{"users":[{"enabled":true}]}`)
			if failure {
				if err == nil || !strings.Contains(err.Error(), "已回滚") || *calls != 2 {
					t.Fatalf("migration failure: %v, restarts=%d", err, *calls)
				}
				assertUpgradeFile(t, u.backups.Binary, current.String())
				return
			}
			if err != nil || *calls != 1 {
				t.Fatalf("migration success: %v, restarts=%d", err, *calls)
			}
			assertUpgradeFile(t, u.backups.Binary, next.String())
			items, err := u.backups.list()
			if err != nil || len(items) != 1 || items[0].Tag != current.tag() {
				t.Fatalf("missing original backup: %+v, %v", items, err)
			}
		})
	}
}

func TestMigrationRefusesEnhancedDataAndChangedConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "users.json")
	if err := checkUpstreamMigrationFiles([]string{path}); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+"-missing", path); err != nil {
		t.Fatal(err)
	}
	if err := checkUpstreamMigrationFiles([]string{path}); err == nil {
		t.Fatal("ignored custom user state path")
	}
	const expected = `{"port":443,"users":["existing"]}`
	for got, same := range map[string]bool{
		`{"users": ["existing"], "port": 443}`: true,
		`{"users": ["new"], "port": 443}`:      false,
		`{"port":443,"users":["existing"]}{}`:  false,
	} {
		if sameUpstreamConfig(strings.NewReader(expected), strings.NewReader(got)) != same {
			t.Fatalf("unexpected config match result for %q", got)
		}
	}
}

func TestMigrationPreservesOrdinaryOpenRCConfiguration(t *testing.T) {
	dir := t.TempDir()
	paths := natOriginLocalPaths{
		Manager: "openrc", DropIn: filepath.Join(dir, "dun"), Environment: filepath.Join(dir, "nat-origin.env"),
		Cert: filepath.Join(dir, "origin.crt"), Key: filepath.Join(dir, "origin.key"), Backup: filepath.Join(dir, "nat-origin-backup.json"),
	}
	if err := os.WriteFile(paths.DropIn, []byte("rc_need=net\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := checkUpstreamMigrationFilesWithNAT(nil, paths); err != nil {
		t.Fatalf("ordinary OpenRC configuration blocked migration: %v", err)
	}
	if err := os.WriteFile(paths.DropIn, natOriginOpenRCConfig(paths), 0644); err != nil {
		t.Fatal(err)
	}
	if err := checkUpstreamMigrationFilesWithNAT(nil, paths); err == nil {
		t.Fatal("allowed migration with an orphaned NAT hook")
	}
	if err := os.Remove(paths.DropIn); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(paths.DropIn+"-missing", paths.DropIn); err != nil {
		t.Fatal(err)
	}
	if err := checkUpstreamMigrationFilesWithNAT(nil, paths); err == nil {
		t.Fatal("allowed migration with an unsafe OpenRC configuration path")
	}
}

func TestMigrationBackupsAreNotOpenedByLegacyRollback(t *testing.T) {
	bridge := mustUpgradeVersion(t, upgradeBridgeTag)
	candidate := mustUpgradeVersion(t, "1.1.6-helper.1-rc.1")
	stable := mustUpgradeVersion(t, "1.1.6-helper.1")
	backup := []upgradeBackup{{Tag: "v1.1.6"}}
	if err := checkUpgradeBackupVersion(bridge, candidate, backup); err == nil {
		t.Fatal("allowed rollback to a version unable to read the original backup")
	}
	if err := checkUpgradeBackupVersion(candidate, stable, backup); err != nil {
		t.Fatal(err)
	}
	backup = append(backup, upgradeBackup{Tag: "v1.1.7"})
	next := mustUpgradeVersion(t, "1.1.7-helper.1-rc.1")
	if err := checkUpgradeBackupVersion(mustUpgradeVersion(t, "1.1.6-helper.5"), next, backup); err == nil {
		t.Fatal("allowed rollback to a helper unable to read the v1.1.7 backup index")
	}
	if err := checkUpgradeBackupVersion(next, mustUpgradeVersion(t, "1.1.7-helper.1"), backup); err != nil {
		t.Fatal(err)
	}
}
