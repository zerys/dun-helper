package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Invoked by tests/openrc-integration.sh in a dedicated Alpine system.
func TestOpenRCIntegration(t *testing.T) {
	if os.Getenv("DUN_OPENRC_INTEGRATION") != "1" {
		t.Skip("requires an isolated Alpine OpenRC system")
	}
	for _, path := range []string{baseDir, selfPath, "/etc/init.d/dun", "/etc/init.d/dun-sb", "/etc/conf.d/dun"} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("test requires a clean system: %s", path)
		}
	}
	detectOS()
	if initSys != "openrc" || !serviceManagerReady() {
		t.Fatal("OpenRC runlevel is unavailable")
	}
	upstream, candidate, singbox := os.Getenv("DUN_TEST_UPSTREAM"), os.Getenv("DUN_TEST_CANDIDATE"), os.Getenv("DUN_TEST_SING_BOX")
	upstreamTag := os.Getenv("DUN_TEST_UPSTREAM_VERSION")
	if upstreamTag == "" {
		upstreamTag = "v1.1.6"
	}
	upstreamVersion, err := parseUpgradeBackupVersion(upstreamTag)
	if err != nil || !upstreamVersion.upstream {
		t.Fatal("expected an official upstream migration fixture")
	}
	successor := os.Getenv("DUN_TEST_SUCCESSOR")
	for _, path := range []string{upstream, candidate, singbox, successor} {
		if !filepath.IsAbs(path) {
			t.Fatal("test binary paths must be absolute")
		}
	}
	writeFixture := func(path string, data []byte, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, mode); err != nil {
			t.Fatal(err)
		}
	}
	readFixture := func(path string) []byte {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	writeFixture(selfPath, readFixture(upstream), 0755)
	writeFixture(sbBin, readFixture(singbox), 0755)
	staging, err := os.MkdirTemp(filepath.Dir(selfPath), ".dun-openrc-fixture-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(staging) })
	for i, source := range []*string{&candidate, &successor} {
		verified := filepath.Join(staging, "dun-"+strconv.Itoa(i))
		writeFixture(verified, readFixture(*source), 0700)
		*source = verified
	}
	st := &State{WS: &WS{Host: "ws.example.test", Port: userTestPort(t), Inner: userTestPort(t), UUID: newUUID(), Path: "/openrc-test"}, CFIP: CFIPOpt{NoDomains: true, NoWetest: true}, Token: randHex(16), Disguise: Disguise{Seed: 1}}
	st.WS.PubPort = st.WS.Port
	st.IP4, st.PortMode = "127.0.0.1", portDirect
	if upstreamTag == "v1.1.7" {
		// The first upstream with SS must migrate directly to the new helper.
		// An older helper could silently ignore the standalone SS listener.
		st.SS = testSingleSS(userTestPort(t))
	}
	state, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	conf, _, err := marshalSBConfig(st, nil, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(statePath, state, 0600)
	writeFixture(sbConf, conf, 0600)
	writeServices()
	for _, name := range []string{svcBox, svcWeb} {
		if err := svcDo("start", name); err != nil {
			t.Fatalf("start %s: %v", name, err)
		}
		name := name
		t.Cleanup(func() { _ = svcDo("stop", name) })
		svcEnable(name)
		if _, err := os.Lstat(filepath.Join("/etc/runlevels/default", name)); err != nil {
			t.Fatalf("enable %s: %v", name, err)
		}
	}
	if err := checkUpstreamMigrationHealth(); err != nil {
		t.Fatal(err)
	}
	boxPID, err := managedServicePID(svcBox)
	if err != nil {
		t.Fatal(err)
	}
	run := func(input, bin string, args ...string) ([]byte, error) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		cmd.Stdin = strings.NewReader(input)
		return cmd.CombinedOutput()
	}
	invoke := func(bin string, args ...string) string {
		t.Helper()
		output, err := run("y\n", bin, args...)
		if err != nil {
			t.Fatalf("%s failed: %v\n%s", args[0], err, output)
		}
		return string(output)
	}
	checkMigration := func() {
		t.Helper()
		if !bytes.Equal(state, readFixture(statePath)) || !bytes.Equal(conf, readFixture(sbConf)) {
			t.Fatal("migration or rollback modified an existing configuration")
		}
		if pid, err := managedServicePID(svcBox); err != nil || pid != boxPID {
			t.Fatal("migration or rollback restarted sing-box")
		}
		if _, err := checkUpgradeServiceIdentity(); err != nil {
			t.Fatal(err)
		}
	}
	// Running a standalone download must not replace the original program
	// ahead of the migration preflight or write any link credentials.
	if out, err := run("", successor, "links"); err == nil || !bytes.Contains(out, []byte("--migrate")) ||
		!bytes.Equal(readFixture(selfPath), readFixture(upstream)) || exists(linksPath) {
		t.Fatal("standalone binary bypassed the installed program before migration")
	}
	invoke(candidate, "upgrade", "migrate-upstream")
	candidateVersion := strings.TrimSpace(invoke(selfPath, "version"))
	if !strings.HasPrefix(candidateVersion, "dun-helper ") {
		t.Fatal("candidate was not installed")
	}
	checkMigration()
	invoke(selfPath, "upgrade", "verify-data")
	backups, err := systemUpgradeBackups().list()
	if err != nil || len(backups) == 0 || backups[0].Tag != upstreamVersion.tag() {
		t.Fatalf("missing upstream rollback backup: %v", err)
	}
	invoke(selfPath, "upgrade", "rollback", backups[0].ID)
	if got := strings.TrimSpace(invoke(selfPath, "version")); got != "dun "+upstreamVersion.String() {
		t.Fatalf("rollback version: %s", got)
	}
	checkMigration()
	invoke(candidate, "upgrade", "migrate-upstream")
	checkMigration()
	t.Log("OpenRC migration, rollback, and re-migration preserved live sing-box and configuration")
	if upstreamTag == "v1.1.7" {
		invoke(selfPath, "upgrade", "verify-data")
		if !st.SS.ready(portOwner, udpOwner) {
			t.Fatal("original single-password SS listener did not survive re-migration")
		}
		return
	}

	cfg := newTestUserAPIHTTPSConfig(t, "127.0.0.1")
	cfg.Listen = net.JoinHostPort("127.0.0.1", strconv.Itoa(userTestPort(t)))
	apiConfig, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(userAPIHTTPSPath, apiConfig, 0600)
	if err := svcDo("restart", svcWeb); err != nil {
		t.Fatal(err)
	}
	if err := checkUpgradeHealth(false); err != nil {
		t.Fatal(err)
	}
	writeFixture(userAPIHTTPSPath, []byte("{invalid JSON"), 0600)
	if err := checkUpgradeHealth(false); err == nil {
		t.Fatal("inactive standalone HTTPS settings with invalid JSON passed upgrade health")
	}
	writeFixture(userAPIHTTPSPath, apiConfig, 0600)
	apiStopped := func() {
		t.Helper()
		for limit := time.Now().Add(2 * time.Second); time.Now().Before(limit); time.Sleep(25 * time.Millisecond) {
			conn, err := net.DialTimeout("tcp", cfg.Listen, 100*time.Millisecond)
			if errors.Is(err, syscall.ECONNREFUSED) {
				return
			}
			if err == nil {
				conn.Close()
			}
		}
		t.Fatal("inactive standalone HTTPS API has not released its port")
	}
	apiStopped()
	readToken := func(action string) string {
		t.Helper()
		lines := strings.Fields(invoke(selfPath, "api", action))
		if len(lines) == 0 || !validNATOriginToken(lines[len(lines)-1]) {
			t.Fatal("missing new management token")
		}
		return lines[len(lines)-1]
	}
	apiToken := readToken("enable")
	_, apiRoots, err := cfg.certificate()
	if err != nil {
		t.Fatal(err)
	}
	apiTransport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: apiRoots, MinVersion: tls.VersionTLS12}}
	defer apiTransport.CloseIdleConnections()
	api := &http.Client{Transport: apiTransport, Timeout: 5 * time.Second}
	request := func(client *http.Client, req *http.Request, expected int) []byte {
		t.Helper()
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s request failed: %v", req.Method, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != expected {
			t.Fatalf("%s request returned %d, want %d", req.Method, resp.StatusCode, expected)
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	newRequest := func(method, url, body string) *http.Request {
		t.Helper()
		req, err := http.NewRequest(method, url, strings.NewReader(body))
		if err != nil {
			t.Fatal("invalid test request")
		}
		return req
	}
	apiRequest := func(body string) *http.Request {
		req := newRequest(http.MethodPost, cfg.url()+userAPIPath, body)
		req.Header.Set("Content-Type", "application/json")
		return req
	}
	request(api, apiRequest(`{"action":"status"}`), http.StatusUnauthorized)
	add := apiRequest(`{"action":"add","name":"openrc-fixture","expires":"1","protocols":["ws"],"request_id":"openrc-add"}`)
	add.Header.Set("Authorization", "Bearer "+apiToken)
	request(api, add, http.StatusCreated)
	registry, err := userRegistryFromDisk()
	if err != nil || len(registry.Users) != 1 {
		t.Fatal("management API failed to persist the test user")
	}
	user := registry.Users[0]
	if !bytes.Contains(readFixture(sbConf), []byte(user.WSUUID)) {
		t.Fatal("the management API did not apply user authentication")
	}

	if candidateVersion == "dun-helper 1.1.6-helper.5" {
		// Probe the successor exactly as the installed upgrade client does.
		// Test the old state and an orphaned user grant independently.
		rejectLegacy := func() {
			t.Helper()
			oldState, oldUsers, oldConfig := readFixture(statePath), readFixture(userRegistryPath), readFixture(sbConf)
			if _, err := run("", successor, "upgrade", "verify-data"); err == nil {
				t.Fatal("successor accepted legacy helper SS2022 data")
			}
			if !bytes.Equal(oldState, readFixture(statePath)) || !bytes.Equal(oldUsers, readFixture(userRegistryPath)) ||
				!bytes.Equal(oldConfig, readFixture(sbConf)) {
				t.Fatal("successor preflight changed existing deployment data")
			}
		}
		if _, err := run("\nn\n", selfPath, "install", "ss2022"); err != nil {
			t.Fatalf("helper.5 SS2022 fixture installation failed: %v", err)
		}
		rejectLegacy()
		invoke(selfPath, "user", "set-protocols", user.Name, "ws,ss2022")
		invoke(selfPath, "remove", "ss2022")
		if !bytes.Contains(readFixture(userRegistryPath), []byte(`"ss2022_key"`)) {
			t.Fatal("helper.5 did not leave the legacy grant for the preflight test")
		}
		rejectLegacy()
		invoke(selfPath, "user", "set-protocols", user.Name, "ws")
		invoke(successor, "upgrade", "verify-data")
		t.Log("OpenRC verified helper.5 upgrade protection for both legacy state and remaining SS2022 grants")
	}

	local := defaultNATOriginLocalPaths()
	before, err := captureNATOriginLocal(local)
	if err != nil {
		t.Fatal(err)
	}
	natTLS := newTestUserAPIHTTPSConfig(t, st.WS.Host)
	writeFixture("/usr/local/share/ca-certificates/dun-openrc-integration.crt", readFixture(natTLS.CAFile), 0644)
	invoke("/usr/sbin/update-ca-certificates", "--fresh")
	gateway := netip.MustParseAddr("127.0.0.1")
	originToken, err := newNATOriginToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := installNATOriginLocal(local, gateway.String(), originToken, readFixture(natTLS.CertFile), readFixture(natTLS.KeyFile)); err != nil {
		t.Fatal(err)
	}
	if err := restartNATOrigin(); err != nil {
		t.Fatal(err)
	}
	if err := checkUpgradeHealth(false); err != nil {
		t.Fatal(err)
	}
	_, natRoots, err := natTLS.certificate()
	if err != nil {
		t.Fatal(err)
	}
	wsAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(st.WS.Port))
	natTransport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: natRoots, ServerName: st.WS.Host, MinVersion: tls.VersionTLS12}}
	defer natTransport.CloseIdleConnections()
	nat := &http.Client{Transport: natTransport, Timeout: 5 * time.Second}
	wsRequest := func(path, token string) *http.Request {
		req := newRequest(http.MethodGet, "https://"+wsAddr+path, "")
		req.Host = st.WS.Host
		if token != "" {
			req.Header.Set(originAuthHeader, token)
		}
		return req
	}
	sub := fmt.Sprintf("%s/%s/clash", userSubscriptionPrefix, user.SubscriptionToken)
	blocked, err := nat.Do(wsRequest(sub, ""))
	if err == nil {
		blocked.Body.Close()
		if blocked.StatusCode != http.StatusNotFound {
			t.Fatalf("unauthenticated origin returned %d", blocked.StatusCode)
		}
	}
	profile := request(nat, wsRequest(sub, originToken), http.StatusOK)
	if !bytes.Contains(profile, []byte(user.WSUUID)) || bytes.Contains(profile, []byte(st.WS.UUID)) {
		t.Fatal("managed subscription isolation failed")
	}
	upgrade := wsRequest(st.WS.Path, originToken)
	upgrade.Header.Set("Connection", "Upgrade")
	upgrade.Header.Set("Upgrade", "websocket")
	const challenge = "dGhlIHNhbXBsZSBub25jZQ=="
	upgrade.Header.Set("Sec-WebSocket-Key", challenge)
	upgrade.Header.Set("Sec-WebSocket-Version", "13")
	resp, err := nat.Do(upgrade)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSwitchingProtocols || checkNATOriginUpgrade(resp, challenge) != nil {
		t.Fatalf("localhost TLS WebSocket handshake returned %d", resp.StatusCode)
	}
	apiLifecycleWebPID, err := managedServicePID(svcWeb)
	if err != nil {
		t.Fatal(err)
	}
	invoke(selfPath, "api", "disable")
	apiStopped()
	request(nat, wsRequest(sub, originToken), http.StatusOK)
	request(nat, wsRequest(userAPIPath, originToken), http.StatusNotFound)
	oldToken := apiToken
	apiToken = readToken("enable")
	checkAPIToken := func(token string, expected int) {
		t.Helper()
		status := apiRequest(`{"action":"status"}`)
		status.Header.Set("Authorization", "Bearer "+token)
		request(api, status, expected)
	}
	checkAPIToken(oldToken, http.StatusUnauthorized)
	checkAPIToken(apiToken, http.StatusOK)
	oldToken = apiToken
	apiToken = readToken("rotate")
	checkAPIToken(oldToken, http.StatusUnauthorized)
	checkAPIToken(apiToken, http.StatusOK)
	if pid, err := managedServicePID(svcWeb); err != nil || pid != apiLifecycleWebPID {
		t.Fatal("API lifecycle restarted the dun HTTPS and WS origin service")
	}
	switchOpenRCFixtureVersion(t, successor)
	profile = request(nat, wsRequest(sub, originToken), http.StatusOK)
	if !bytes.Contains(profile, []byte(user.WSUUID)) {
		t.Fatal("user subscription changed after the helper upgrade")
	}
	status := apiRequest(`{"action":"status"}`)
	status.Header.Set("Authorization", "Bearer "+apiToken)
	request(api, status, http.StatusOK)

	// The serving process already cached this subscription. Apply actual CLI
	// mutations in a separate process and verify both the cache and sing-box.
	invoke(selfPath, "user", "disable", user.Name)
	request(nat, wsRequest(sub, originToken), http.StatusNotFound)
	if bytes.Contains(readFixture(sbConf), []byte(user.WSUUID)) {
		t.Fatal("CLI disable left the user in the live sing-box configuration")
	}
	invoke(selfPath, "user", "enable", user.Name)
	request(nat, wsRequest(sub, originToken), http.StatusOK)
	invoke(selfPath, "user", "set-protocols", user.Name, "none")
	if profile := request(nat, wsRequest(sub, originToken), http.StatusOK); bytes.Contains(profile, []byte(user.WSUUID)) {
		t.Fatal("subscription still exposes a revoked protocol after CLI mutation")
	}
	invoke(selfPath, "user", "set-protocols", user.Name, "ws")
	request(nat, wsRequest(sub, originToken), http.StatusOK)

	expires := time.Now().Add(7 * time.Second).UTC().Truncate(time.Second)
	invoke(selfPath, "user", "set-expire", user.Name, expires.Format(time.RFC3339))
	revoked := func() bool {
		_, err := os.Lstat(userExpiryStopPath)
		return os.IsNotExist(err) && !bytes.Contains(readFixture(sbConf), []byte(user.WSUUID)) && svcActive(svcBox)
	}
	for limit := expires.Add(38 * time.Second); time.Now().Before(limit); time.Sleep(500 * time.Millisecond) {
		if revoked() {
			break
		}
	}
	if !revoked() {
		t.Fatal("background expiry did not revoke sing-box credentials")
	}
	request(nat, wsRequest(sub, originToken), http.StatusNotFound)
	invoke(selfPath, "user", "set-expire", user.Name, "+1")
	if profile := request(nat, wsRequest(sub, originToken), http.StatusOK); !bytes.Contains(profile, []byte(user.WSUUID)) || !bytes.Contains(readFixture(sbConf), []byte(user.WSUUID)) {
		t.Fatal("renewing the expired user did not restore the subscription and sing-box configuration")
	}
	// Install the upstream single-password listener with a managed WS user
	// still active. Neither the old nor the new SS name is a user grant.
	beforeUsers := readFixture(userRegistryPath)
	if _, err := run("y\n1\n\nn\n", selfPath, "install", "ss"); err != nil {
		t.Fatalf("SS installation failed: %v", err)
	}
	installed, err := loadStateStrict()
	if err != nil || installed.SS == nil || installed.SS.Password == "" || installed.SS.Method != "2022-blake3-aes-128-gcm" ||
		installed.WS == nil || installed.WS.UUID != st.WS.UUID || !bytes.Equal(beforeUsers, readFixture(userRegistryPath)) {
		t.Fatal("SS installation failed to preserve the original WS and managed accounts")
	}
	if err := checkUpgradeHealth(false); err != nil {
		t.Fatal(err)
	}
	ssReady := func() bool {
		return portOwner(installed.SS.Port) == "ours" && udpOwner(installed.SS.Port) == "ours"
	}
	if !ssReady() {
		t.Fatal("SS TCP or UDP listener not running")
	}
	profile = request(nat, wsRequest(sub, originToken), http.StatusOK)
	if !bytes.Contains(profile, []byte(user.WSUUID)) || bytes.Contains(profile, []byte(installed.SS.Password)) ||
		bytes.Contains(profile, []byte("type: ss")) {
		t.Fatal("managed WS subscription changed or exposed the standalone SS node")
	}
	for _, protocol := range []string{"ss", "ss2022"} {
		req := apiRequest(fmt.Sprintf(`{"action":"set_protocols","user":"openrc-fixture","protocols":[%q],"request_id":"grant-%s"}`, protocol, protocol))
		req.Header.Set("Authorization", "Bearer "+apiToken)
		request(api, req, http.StatusBadRequest)
	}
	prompt, err := run("24\n8\n"+user.Name+"\nall\n0\n0\n", selfPath)
	if err != nil || !bytes.Contains(prompt, []byte("当前授权：ws\n")) ||
		!bytes.Contains(prompt, []byte("可用协议：ws\n")) || bytes.Contains(prompt, []byte("all、none")) {
		t.Fatal("managed protocol menu should only list WS")
	}
	reg, err := userRegistryFromDisk()
	if err != nil || len(reg.Users) != 1 || strings.Join(reg.Users[0].Protocols, ",") != "ws" ||
		reg.Users[0].WSUUID != user.WSUUID || reg.Users[0].SubscriptionToken != user.SubscriptionToken {
		t.Fatal("setting all protocols changed WS credentials or included the standalone SS node")
	}
	invoke(selfPath, "user", "delete", user.Name)
	request(nat, wsRequest(sub, originToken), http.StatusNotFound)
	if !bytes.Contains(readFixture(sbConf), []byte(installed.SS.Password)) || !ssReady() {
		t.Fatal("deleting a managed WS user changed the standalone SS listener")
	}
	if err := restoreNATOriginLocal(local, before); err != nil {
		t.Fatal(err)
	}
	if err := restartNATOrigin(); err != nil {
		t.Fatal(err)
	}
	if err := checkUpgradeHealth(false); err != nil {
		t.Fatal(err)
	}
	t.Log("OpenRC verified HTTPS API authentication, local NAT TLS/WebSocket, isolated subscription, expiry and recovery")

	// Both helper.4 and helper.5 would ignore an upstream "ss" state field
	// while validating the still-present WS listener.
	backups, err = systemUpgradeBackups().list()
	if err != nil || len(backups) == 0 || backups[0].Tag != "v"+strings.TrimPrefix(candidateVersion, "dun-helper ") {
		t.Fatal("missing pre-upgrade backup")
	}
	previous := backups[0]
	output, err := run("y\n", selfPath, "upgrade", "rollback", previous.ID)
	if err == nil || !bytes.Contains(output, []byte("SS")) || !ssReady() {
		t.Fatal("rollback did not protect the active SS listener")
	}
	invoke(selfPath, "remove", "ss")
	if !bytes.Equal(state, readFixture(statePath)) || !bytes.Equal(conf, readFixture(sbConf)) ||
		portOwner(installed.SS.Port) != "" || udpOwner(installed.SS.Port) != "" {
		t.Fatal("SS removal changed the prior WS state or left a listener")
	}
	invoke(selfPath, "upgrade", "rollback", previous.ID)
	if strings.TrimSpace(invoke(selfPath, "version")) != candidateVersion ||
		!bytes.Equal(state, readFixture(statePath)) || !bytes.Equal(conf, readFixture(sbConf)) {
		t.Fatal("rollback after SS removal failed to preserve the original WS configuration")
	}
	invoke(selfPath, "upgrade", "verify-data")
	t.Logf("OpenRC blocked %s rollback with SS active and verified it after removal", previous.Tag)
}

func switchOpenRCFixtureVersion(t *testing.T, successor string) {
	t.Helper()
	u := systemDunUpdater()
	// The public Cloudflare edge is exercised separately. This system has an
	// isolated network and still checks its actual TLS listener and service PID.
	u.health = func() error { return checkUpgradeHealth(false) }
	current, err := u.current()
	if err != nil {
		t.Fatal(err)
	}
	next, err := runningUpgradeVersion(successor)
	if err != nil || next.compare(current) <= 0 {
		t.Fatalf("upgrade fixture version: %v", err)
	}
	src, info, err := openUpgradeRegular(successor)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	stage, err := u.backups.newStage()
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(stage.Name())
	_, _, copyErr := hashUpgradeFile(stage, src, info.Size(), maxUpgradeBinarySize)
	if closeErr := stage.Close(); copyErr != nil || closeErr != nil {
		t.Fatal("could not stage the next helper fixture")
	}
	unlock, err := lockUpgradeState()
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if err := u.switchBinary(stage.Name(), next, current, currentUpgradeManifest(next.String())); err != nil {
		t.Fatal(err)
	}
	t.Log("OpenRC helper-to-helper upgrade retained active NAT, HTTPS API and user data")
}
