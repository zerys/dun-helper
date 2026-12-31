package main

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestUserMenuInstalledProtocolsAndCurrentGrants(t *testing.T) {
	store, st, runtime := testUserStore(t)
	st.SS = testSingleSS(22333)
	st.TLS = &TLSHost{Host: "tls.example.org"}
	st.AnyTLS = &AnyTLS{Port: 22334, PubPort: 22334, Password: randHex(32)}
	now := time.Now().UTC()
	request := func(req UserRequest) (UserResponse, error) { return store.request(req, now) }
	run := func(input string) string {
		t.Helper()
		_, text := runNATMenuTest(t, input, func() { userMenu(request) })
		return text
	}
	add := run("3\nAlice\nws\n30\n0\n")
	if !strings.Contains(add, "可用协议：ws,anytls") || !strings.Contains(add, "[all]") || strings.Contains(add, "reality") {
		t.Fatalf("add did not list only installed protocols: %s", add)
	}
	first, err := store.readUsers()
	if err != nil || len(first.Users) != 1 || !slices.Equal(first.Users[0].Protocols, []string{"ws"}) {
		t.Fatal("menu did not grant just the requested protocol")
	}
	u := first.Users[0]
	edit := run("8\nalice\nnone\nws,ws\nreality\nss2022\nss\nanytls， WS\n0\n")
	for _, expected := range []string{"Alice 当前授权：ws", "可用协议：ws,anytls", "替换原授权", "4. 禁用用户", "0 返回） [0]"} {
		if !strings.Contains(edit, expected) {
			t.Fatalf("edit prompt missing %q: %s", expected, edit)
		}
	}
	if strings.Contains(edit, "none") || strings.Count(edit, "协议名不能重复") != 5 {
		t.Fatal("empty, duplicate or uninstalled choices should retry without a write")
	}
	updated, err := store.readUsers()
	if err != nil || len(updated.Users) != 1 || runtime.restarts != 2 {
		t.Fatal("unexpected user write or restart after editing")
	}
	got := updated.Users[0]
	if got.ID != u.ID || !slices.Equal(got.Protocols, []string{"ws", "anytls"}) || got.AnyTLSPassword != u.AnyTLSPassword ||
		got.WSUUID != u.WSUUID || got.SubscriptionToken != u.SubscriptionToken ||
		got.ExpiresAt == nil || u.ExpiresAt == nil || !got.ExpiresAt.Equal(*u.ExpiresAt) {
		t.Fatal("menu update lost the selected protocols or changed existing account data")
	}
	run("8\n" + u.ID + "\nall\n8\nalice\n\n8\nalice\n0\n3\nbob\n0\n0\n")
	if runtime.restarts != 2 {
		t.Fatal("unchanged or canceled choices restarted sing-box")
	}
	run("4\nalice\n5\nalice\n0\n")
	restored, err := store.readUsers()
	if err != nil || len(restored.Users) != 1 || !restored.Users[0].Enabled || restored.Users[0].AnyTLSPassword != got.AnyTLSPassword ||
		!slices.Equal(restored.Users[0].Protocols, got.Protocols) {
		t.Fatal("disable/enable must preserve keys and grants")
	}
}

func TestUserMenuProtocolChoicesAreBoundToDisplayedState(t *testing.T) {
	st := &State{Reality: &Reality{}, WS: &WS{}, AnyTLS: &AnyTLS{}, Hy2: &Hy2{}, SS: testSingleSS(23456)}
	original := UserInfo{Name: "alice", ID: newUUID()}
	var writes []UserRequest
	request := func(req UserRequest) (UserResponse, error) {
		if req.Action == "status" {
			snapshot := []UserInfo{defaultUserInfo(st), original}
			st.Hy2 = nil
			return UserResponse{Users: snapshot}, nil
		}
		writes = append(writes, req)
		return UserResponse{}, nil
	}
	_, text := runNATMenuTest(t, "3\nbob\n\n\n8\nalice\nALL\n0\n", func() { userMenu(request) })
	if !strings.Contains(text, "可用协议：reality,ws,anytls,hy2") || !strings.Contains(text, "当前授权：无") ||
		strings.Count(text, "hy2") != 1 || strings.Contains(text, ",ss") || len(writes) != 2 {
		t.Fatal("protocol choices were not refreshed between add and edit")
	}
	if writes[0].Action != "add" || !slices.Equal(writes[0].Protocols, userProtocols) ||
		writes[1].Action != "set_protocols" || writes[1].User != original.ID || !slices.Equal(writes[1].Protocols, installedUserProtocols(st)) {
		t.Fatal("all must use the displayed set and edits must target the original account ID")
	}
}

func TestUserMenuProtocolErrorsDoNotWrite(t *testing.T) {
	for _, tc := range []struct {
		input, message string
		state          *State
	}{
		{"3\nbob\n0\n", "暂无可用协议", &State{}},
		{"3\nbob\n0\n", "暂无可用协议", &State{SS: testSingleSS(23456)}},
		{"8\nmissing\n0\n", "用户不存在", &State{WS: &WS{}}},
		{"8\ndefault\n0\n", "受到保护", &State{WS: &WS{}}},
		{"8\nalice\n0\n", "读取失败", nil},
		{"3\nbob\nnone\n\n0\n", "协议名不能重复", &State{WS: &WS{}}},
		{"8\nalice\nnone\n0\n0\n", "协议名不能重复", &State{WS: &WS{}}},
	} {
		_, text := runNATMenuTest(t, tc.input, func() {
			userMenu(func(req UserRequest) (UserResponse, error) {
				if req.Action != "status" {
					t.Fatalf("unexpected mutation %s", req.Action)
				}
				if tc.state == nil {
					return UserResponse{}, errors.New("读取失败")
				}
				return UserResponse{Users: []UserInfo{defaultUserInfo(tc.state), {Name: "alice", ID: newUUID()}}}, nil
			})
		})
		if !strings.Contains(text, tc.message) {
			t.Errorf("missing %q for %q", tc.message, tc.input)
		}
	}
	legacy, err := parseUserCLI([]string{"set-protocols", "alice", "none"})
	if err != nil || legacy.Protocols == nil || len(legacy.Protocols) != 0 {
		t.Fatal("existing CLI calls must still support explicit revocation")
	}
}
