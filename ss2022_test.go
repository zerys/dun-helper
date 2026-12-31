package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func testSingleSS(port int) *SS {
	const method = "2022-blake3-aes-128-gcm"
	return &SS{Port: port, PubPort: port, Method: method, Password: newSSPassword(method)}
}

func TestSSStateAndRollback(t *testing.T) {
	for _, raw := range []string{
		`null`, `{"ss2022":{},"ws":{"port":1234}}`, `{"ss2022":null,"ss":{}}`,
		`{"ss":{"port":9001,"pub_port":9001,"method":"unknown","password":"invalid"}}`,
	} {
		if _, err := decodeState([]byte(raw)); err == nil || strings.Contains(err.Error(), "invalid") {
			t.Fatal("invalid or legacy SS state accepted or disclosed")
		}
	}
	for _, method := range ss2022Methods {
		ss := &SS{Port: 20001, PubPort: 30001, Method: method.name, Password: newSSPassword(method.name)}
		st := &State{SS: ss, PortMode: portMapped, Hy2: &Hy2{Port: 20002, PubPort: 30002}}
		body, err := json.Marshal(st)
		if err != nil || !bytes.Contains(body, []byte(`"ss":`)) || bytes.Contains(body, []byte(`"ss2022":`)) {
			t.Fatal("expected only the upstream SS field")
		}
		got, err := decodeState(body)
		if err != nil || got.SS == nil || *got.SS != *ss {
			t.Fatalf("failed to preserve %s SS state", method.name)
		}
		old := mustUpgradeVersion(t, "1.1.6-helper.5")
		next := mustUpgradeVersion(t, "1.1.7-helper.1-rc.1")
		if checkSSRollback(st, old) == nil || checkSSRollback(st, next) != nil || checkSSRollback(&State{}, old) != nil {
			t.Fatal("incorrect SS rollback guard")
		}
		ss.Password = "invalid"
		if err := st.validateSS(); err == nil || strings.Contains(err.Error(), ss.Password) {
			t.Fatal("malformed SS password accepted or disclosed")
		}
	}
}

func TestSSPortProtection(t *testing.T) {
	st := &State{SS: testSingleSS(20001), PortMode: portMapped, Hy2: &Hy2{Port: 20002, PubPort: 30002}}
	st.SS.PubPort = 30001
	runNATMenuTest(t, "30002\n30003\n30001\n30004\n", func() {
		if askPubPort(st, 20001, "ss") != 30003 || askPubPort(st, 20002, "hy2") != 30004 {
			t.Error("overlapping external TCP/UDP mapping accepted")
		}
	})
	for _, conflict := range []*State{
		{TestPort: st.SS.Port}, {WS: &WS{Inner: st.SS.Port}}, {Hy2: &Hy2{Port: st.SS.Port}},
		{WS: &WS{Port: 20003, PubPort: st.SS.PubPort}},
		{Hy2: &Hy2{HopStart: st.SS.Port - 1, HopEnd: st.SS.Port + 1}},
		{Outbounds: []*Outbound{{Endpoint: true, Config: map[string]any{"listen_port": st.SS.Port}}}},
	} {
		conflict.SS = st.SS
		if conflict.validateSS() == nil {
			t.Fatal("accepted SS port collision")
		}
	}
	runNATMenuTest(t, "n\n", func() {
		fresh := &State{}
		if installSS(fresh) || fresh.SS != nil {
			t.Fatal("canceled SS install changed state")
		}
	})
}

func TestSS2022OnlyRejectsManagedUsers(t *testing.T) {
	st := &State{IP4: "192.0.2.1", SS: testSingleSS(22333)}
	reg, now := &UserRegistry{}, time.Now()
	if len(installedUserProtocols(st)) != 0 || !st.installed() {
		t.Fatal("the single-password inbound must not be a managed protocol")
	}
	stale := &ManagedUser{Enabled: true, Protocols: []string{"ss", "ss2022"}}
	if managedUserSubscriptionState(st, stale, now).SS != nil {
		t.Fatal("a stale managed grant must never expose the upstream SS password")
	}
	for _, protocols := range [][]string{nil, {"all"}, {"ss"}, {"ss2022"}} {
		if _, err := mutateUsers(reg, st, UserRequest{Action: "add", Name: "alice", Protocols: protocols}, now); !errors.Is(err, errUserInvalid) {
			t.Fatal("created a user with no usable managed protocol")
		}
	}
	links := defaultManagedUserLinks(st)
	if len(links.Links) != 1 || !strings.HasPrefix(links.Links[0], "ss://") || links.V2Ray != "" || links.Clash != "" {
		t.Fatal("standalone SS should provide just the original direct link")
	}
	st.WS = &WS{}
	if _, err := mutateUsers(reg, st, UserRequest{Action: "add", Name: "alice"}, now); err != nil {
		t.Fatal(err)
	}
	for _, protocol := range []string{"ss", "ss2022"} {
		req, err := parseUserCLI([]string{"set-protocols", "alice", "ws," + protocol})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := mutateUsers(reg, st, req, now); !errors.Is(err, errUserInvalid) {
			t.Fatal("CLI granted a single-password protocol")
		}
	}
	st.WS = nil
	if _, err := mutateUsers(reg, st, UserRequest{Action: "set_protocols", User: "alice", Protocols: []string{"all"}}, now); !errors.Is(err, errUserInvalid) ||
		!slices.Equal(reg.Users[0].Protocols, []string{"ws"}) {
		t.Fatal("all must not erase existing grants when only SS is installed")
	}
}

func TestSS2022APIAndSubscriptionIsolation(t *testing.T) {
	store, st, runtime := testUserStore(t)
	st.IP4, st.IP6, st.SS = "192.0.2.1", "2001:db8::1", testSingleSS(22222)
	st.Token, st.CFIP = randHex(32), CFIPOpt{NoWetest: true, NoDomains: true}
	now := time.Now().UTC()
	token := randHex(32)
	api := newUserAPIHandler(func(d [32]byte) bool { return d == sha256.Sum256([]byte(token)) },
		func(r UserRequest, _ [32]byte) (UserResponse, error) { return store.request(r, now) })
	post := func(body, bearer string, code int) userAPIResponse {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, userAPIPath, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+bearer)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		api.ServeHTTP(w, req)
		var reply userAPIResponse
		if w.Code != code || json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.OK != (code < 400) {
			t.Fatalf("unexpected API response, status %d, want %d", w.Code, code)
		}
		return reply
	}
	const admin = `{"action":"links","user":"dun"}`
	if post(admin, randHex(32), 401).Links != nil {
		t.Fatal("unauthenticated request obtained original links")
	}
	post(`{"action":"add","name":"bad","protocols":["ss"],"request_id":"bad-ss"}`, token, 400)
	post(`{"action":"add","name":"bad","protocols":["ss2022"],"request_id":"bad-legacy"}`, token, 400)
	const add = `{"action":"add","name":"alice","protocols":["all"],"request_id":"all"}`
	post(add, token, 201)
	post(add, token, 201)
	post(`{"action":"set_protocols","user":"alice","protocols":["ws","ss"],"request_id":"bad-mixed"}`, token, 400)
	data, err := store.readUsers()
	if err != nil || len(data.Users) != 1 || !slices.Equal(data.Users[0].Protocols, []string{"ws"}) || runtime.restarts != 1 {
		t.Fatal("unexpected grants or writes for rejected and repeated requests")
	}
	alice := &data.Users[0]
	status, _ := json.Marshal(post(`{"action":"status"}`, token, 200))
	if bytes.Contains(status, []byte(st.SS.Password)) || bytes.Contains(status, []byte(alice.WSUUID)) || bytes.Contains(status, []byte(st.Token)) {
		t.Fatal("status disclosed credentials")
	}
	links := post(`{"action":"links","user":"alice"}`, token, 200).Links
	if links == nil || links.V2Ray == "" || links.Clash == "" {
		t.Fatal("missing managed subscription links")
	}
	checkIsolated := func(body string) {
		t.Helper()
		if !strings.Contains(body, alice.WSUUID) {
			t.Fatal("missing managed credential")
		}
		if strings.Contains("\n"+body, "\nss://") {
			t.Fatal("original SS link leaked into managed links")
		}
		for _, secret := range []string{"type: ss", st.SS.Password, st.WS.UUID, st.Token} {
			if strings.Contains(body, secret) {
				t.Fatal("original node or subscription leaked into managed links")
			}
		}
	}
	checkIsolated(strings.Join(links.Links, "\n"))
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
			if err != nil {
				t.Fatal(err)
			}
			body = string(raw)
		}
		checkIsolated(body)
	}
	original := post(admin, token, 200).Links
	if original == nil || strings.Count("\n"+strings.Join(original.Links, "\n"), "\nss://") != 2 || original.V2Ray != subBase(st)+"/sub" {
		t.Fatal("the authenticated administrator lost the original dual-stack SS links or subscription")
	}
	cfg, _ := sbConfigWithUsers(st, &data.UserRegistry, now)
	ssCount := 0
	for _, raw := range cfg["inbounds"].([]any) {
		in := raw.(map[string]any)
		if in["type"] == "shadowsocks" {
			ssCount++
			if _, hasUsers := in["users"]; hasUsers || in["password"] != st.SS.Password {
				t.Fatal("managed user changed the upstream SS authentication model")
			}
		}
	}
	if ssCount != 1 {
		t.Fatal("expected exactly one upstream SS inbound")
	}
}

func TestSS2022LegacyRegistryRejected(t *testing.T) {
	store, st, runtime := testUserStore(t)
	now := time.Now()
	if _, err := store.request(UserRequest{Action: "add", Name: "alice"}, now); err != nil {
		t.Fatal(err)
	}
	valid, err := os.ReadFile(store.registry)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(valid, &raw); err != nil {
		t.Fatal(err)
	}
	user := raw["users"].([]any)[0].(map[string]any)
	user["ss2022_key"] = testSingleSS(22333).Password
	keyOnly, _ := json.Marshal(raw)
	user["protocols"] = []string{"ws", "ss2022"}
	withGrant, _ := json.Marshal(raw)
	delete(user, "ss2022_key")
	grantOnly, _ := json.Marshal(raw)
	for _, blob := range [][]byte{keyOnly, withGrant, grantOnly, append(valid, []byte("{}")...), []byte("null")} {
		if err := writeNATOriginFile(store.registry, blob, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := store.request(UserRequest{Action: "disable", User: "alice"}, now); err == nil {
			t.Fatal("invalid or legacy registry accepted for mutation")
		}
		if after, err := os.ReadFile(store.registry); err != nil || !bytes.Equal(blob, after) || runtime.restarts != 1 {
			t.Fatal("rejected update modified the registry or restarted sing-box")
		}
	}
	tx, _ := json.Marshal(userTransaction{Registry: natOriginLocalFile{Present: true, Data: keyOnly}})
	if err := writeNATOriginFile(store.journal, tx, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.recover(st); err == nil || runtime.restarts != 1 {
		t.Fatal("recovery silently discarded a legacy key")
	}
}
