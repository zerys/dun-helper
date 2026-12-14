package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func testSS2022(port int) *SS2022 {
	return &SS2022{Port: port, PubPort: port, ServerKey: newSS2022Key(), UserKey: newSS2022Key()}
}

func TestSS2022PortMappingAndCancelReset(t *testing.T) {
	st := &State{SS2022: testSS2022(20001), PortMode: portMapped, Hy2: &Hy2{Port: 20002, PubPort: 30002}}
	st.SS2022.PubPort = 30001
	runNATMenuTest(t, "30002\n30003\n30001\n30004\n", func() {
		if askPubPort(st, 20001, "ss2022") != 30003 || askPubPort(st, 20002, "hy2") != 30004 {
			t.Error("overlapping external TCP/UDP mapping accepted")
		}
	})
	st.Hy2 = nil
	before := *st.SS2022
	runNATMenuTest(t, "1\nn\n", func() { resetSecret(st) })
	if *st.SS2022 != before {
		t.Fatal("canceled reset modified SS2022 keys")
	}
}

func TestSS2022OnlyAndPortChecks(t *testing.T) {
	st := &State{IP6: "2001:db8::1", SS2022: testSS2022(22333)}
	ss := st.SS2022
	ss.PubPort = 33222
	ss.ServerKey = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0xfb}, 16))
	if !st.installed() || st.needTLS() || !st.hasMappedPorts() || st.usedPorts("")[ss.Port] != "ss2022" ||
		st.usedPorts("ss2022")[ss.Port] != "" || st.validateSS2022() != nil {
		t.Fatal("standalone SS2022 should require only its TCP and UDP port")
	}
	links := defaultManagedUserLinks(st)
	if len(links.Links) != 1 || links.V2Ray != "" || links.Clash != "" {
		t.Fatal("SS2022 must not create an unprotected subscription endpoint")
	}
	link := links.Links[0]
	if !strings.HasPrefix(link, "ss://2022-blake3-aes-128-gcm:") || !strings.Contains(link, "@[2001:db8::1]:33222#") ||
		!strings.Contains(link, "%2B") || !strings.Contains(link, "%2F") || !strings.Contains(link, "%3D%3D%3A") {
		t.Fatal("expected a percent-encoded SIP002 link with the mapped IPv6 address")
	}
	parsed, err := parseSS(link)
	if err != nil || parsed.Config["method"] != ss2022Method || parsed.Config["password"] != ss.ServerKey+":"+ss.UserKey {
		t.Fatal("SS2022 link did not round-trip through the outbound parser")
	}
	clash := subClash(st)
	if !strings.Contains(clash, "server: \"2001:db8::1\"") || !strings.Contains(clash, "port: 33222") ||
		!strings.Contains(clash, "cipher: "+ss2022Method) || !strings.Contains(clash, "password: "+q(ss.ServerKey+":"+ss.UserKey)) {
		t.Fatal("incorrect standalone Clash SS2022 node")
	}
	ours := func(port int) string {
		if port == ss.Port {
			return "ours"
		}
		return ""
	}
	down := func(int) string { return "" }
	if !ss.ready(ours, ours) || ss.ready(ours, down) || ss.ready(down, ours) {
		t.Fatal("both TCP and UDP must be ready")
	}
	for _, conflict := range []*State{
		{TestPort: ss.Port}, {WS: &WS{Inner: ss.Port}}, {Hy2: &Hy2{Port: ss.Port}},
		{Hy2: &Hy2{HopStart: ss.Port - 1, HopEnd: ss.Port + 1}},
		{Outbounds: []*Outbound{{Endpoint: true, Config: map[string]any{"listen_port": ss.Port}}}},
	} {
		conflict.SS2022 = ss
		if conflict.validateSS2022() == nil {
			t.Fatal("accepted SS2022 port collision")
		}
	}
	legacy, _ := parseUpgradeVersion("1.1.6-helper.4")
	next, _ := parseUpgradeVersion("1.1.6-helper.5-rc.1")
	if checkSS2022Rollback(st, legacy) == nil || checkSS2022Rollback(st, next) != nil || checkSS2022Rollback(&State{}, legacy) != nil {
		t.Fatal("unexpected SS2022 rollback compatibility")
	}
}

func TestSS2022LegacyGrantsAndTransactions(t *testing.T) {
	store, st, runtime := testUserStore(t)
	now := time.Now().UTC()
	request := func(req UserRequest) UserResponse {
		t.Helper()
		result, err := store.request(req, now)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	request(UserRequest{Action: "add", Name: "legacy"})
	old, _ := store.readUsers()
	st.IP4, st.SS2022 = "192.0.2.1", testSS2022(22222)
	if old.Users[0].SS2022Key != "" || old.validate() != nil || old.Users[0].allows("ss2022", now) {
		t.Fatal("an existing account received an implicit SS2022 grant")
	}
	before, _ := json.Marshal(old)
	if bytes.Contains(before, []byte("ss2022")) {
		t.Fatal("SS2022 changed the legacy registry format")
	}
	legacyLink := request(UserRequest{Action: "links", User: "legacy"}).Links
	for _, link := range legacyLink.Links {
		if strings.HasPrefix(link, "ss://") {
			t.Fatal("unauthorized SS2022 link")
		}
	}
	grant, err := parseUserCLI([]string{"set-protocols", "legacy", "ws,ss2022"})
	if err != nil {
		t.Fatal(err)
	}
	request(grant)
	users, _ := store.readUsers()
	u := users.Users[0]
	if !validSS2022Key(u.SS2022Key) || !bytes.Contains(runtime.applied, []byte(u.SS2022Key)) ||
		u.WSUUID != old.Users[0].WSUUID || u.SubscriptionToken != old.Users[0].SubscriptionToken {
		t.Fatal("grant changed other credentials or failed to apply")
	}
	restarts := runtime.restarts
	request(grant)
	if runtime.restarts != restarts {
		t.Fatal("repeating a grant restarted sing-box")
	}
	runtime.rejectRestarts = 1
	revoke := UserRequest{Action: "set_protocols", User: "legacy", Protocols: []string{"ws"}}
	if _, err := store.request(revoke, now); err == nil || !bytes.Contains(runtime.applied, []byte(u.SS2022Key)) {
		t.Fatal("failed restart did not roll back the previous SS2022 configuration")
	}
	request(revoke)
	if bytes.Contains(runtime.applied, []byte(u.SS2022Key)) || !bytes.Contains(runtime.applied, []byte(u.WSUUID)) {
		t.Fatal("revocation removed the wrong credentials")
	}
	request(grant)
	users, _ = store.readUsers()
	if users.Users[0].SS2022Key == u.SS2022Key {
		t.Fatal("regrant restored a revoked SS2022 key")
	}
	request(UserRequest{Action: "delete", User: "legacy"})
	if bytes.Contains(runtime.applied, []byte(users.Users[0].SS2022Key)) || !bytes.Contains(runtime.applied, []byte(st.SS2022.UserKey)) {
		t.Fatal("delete did not isolate the default account")
	}
}

func TestSS2022APIAndSubscriptionIsolation(t *testing.T) {
	store, st, _ := testUserStore(t)
	st.IP4, st.SS2022 = "192.0.2.1", testSS2022(22222)
	now := time.Now().UTC()
	token := randHex(32)
	api := newUserAPIHandler(func(d [32]byte) bool { return d == sha256.Sum256([]byte(token)) },
		func(r UserRequest, _ [32]byte) (UserResponse, error) { return store.request(r, now) })
	post := func(body string, code int) userAPIResponse {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, userAPIPath, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		api.ServeHTTP(w, req)
		var reply userAPIResponse
		if w.Code != code || json.Unmarshal(w.Body.Bytes(), &reply) != nil || !reply.OK {
			t.Fatalf("unexpected API response, status %d", w.Code)
		}
		return reply
	}
	add := `{"action":"add","name":"alice","protocols":["ss2022"],"request_id":"grant-1"}`
	post(add, 201)
	post(add, 201)
	post(`{"action":"add","name":"bob","request_id":"grant-2"}`, 201)
	data, err := store.readUsers()
	if err != nil || len(data.Users) != 2 {
		t.Fatal("unexpected registry after retried add")
	}
	alice, bob := &data.Users[0], &data.Users[1]
	if alice.SS2022Key == bob.SS2022Key || !validSS2022Key(bob.SS2022Key) {
		t.Fatal("all-protocol account did not get an independent credential")
	}
	status, _ := json.Marshal(post(`{"action":"status"}`, 200))
	for _, key := range []string{alice.SS2022Key, bob.SS2022Key, st.SS2022.UserKey, st.SS2022.ServerKey} {
		if bytes.Contains(status, []byte(key)) {
			t.Fatal("status disclosed a key")
		}
	}
	links := post(`{"action":"links","user":"alice"}`, 200).Links
	if links == nil || len(links.Links) != 1 || links.V2Ray == "" || links.Clash == "" {
		t.Fatal("missing links for SS2022 subscriber on existing WS site")
	}
	var cache subscriptionUserCache
	for _, addr := range []string{links.V2Ray, links.Clash} {
		w := httptest.NewRecorder()
		userSubscriptionHandler(w, httptest.NewRequest(http.MethodGet, addr, nil), func(token string) (*State, *ManagedUser, error) {
			return cache.lookup(store, store.config+".lock", token)
		})
		if w.Code != http.StatusOK {
			t.Fatalf("subscription HTTP %d", w.Code)
		}
		body := w.Body.String()
		if addr == links.V2Ray {
			raw, err := base64.StdEncoding.DecodeString(body)
			if err != nil || string(raw) != links.Links[0] {
				t.Fatal("v2ray subscription differs from authorized link")
			}
			body, _ = url.PathUnescape(string(raw))
		}
		if !strings.Contains(body, st.SS2022.ServerKey+":"+alice.SS2022Key) || strings.Contains(body, bob.SS2022Key) ||
			strings.Contains(body, st.SS2022.UserKey) || strings.Contains(body, st.WS.UUID) || strings.Contains(body, alice.WSUUID) {
			t.Fatal("subscription leaked another credential or protocol")
		}
	}
	post(`{"action":"set_protocols","user":"alice","protocols":[],"request_id":"revoke"}`, 200)
	state, refreshed, err := cache.lookup(store, store.config+".lock", alice.SubscriptionToken)
	if err != nil || len(buildNodes(managedUserSubscriptionState(state, refreshed, now))) != 0 {
		t.Fatal("cached subscription retained revoked SS2022 access")
	}
}

func TestSS2022InvalidKeys(t *testing.T) {
	st := &State{IP4: "192.0.2.10", SS2022: testSS2022(33555)}
	reg := &UserRegistry{}
	now := time.Now()
	for _, name := range []string{"alice", "bob"} {
		if _, err := mutateUsers(reg, st, UserRequest{Action: "add", Name: name}, now); err != nil {
			t.Fatal(err)
		}
	}
	u := &reg.Users[0]
	for _, key := range []string{"", "bad", randHex(32), reg.Users[1].SS2022Key} {
		u.SS2022Key = key
		if err := reg.validate(); err == nil {
			t.Fatal("invalid or duplicate user key was accepted")
		}
	}
	for _, key := range []string{st.SS2022.UserKey, st.SS2022.ServerKey} {
		u.SS2022Key = key
		if _, _, err := marshalSBConfig(st, reg, now); err == nil || managedUserSubscriptionState(st, u, now).SS2022 != nil {
			t.Fatal("allowed user key reuse of a protected credential")
		}
	}
	st.SS2022.UserKey = st.SS2022.ServerKey
	if st.validateSS2022() == nil {
		t.Fatal("accepted server key as default user credential")
	}
}
