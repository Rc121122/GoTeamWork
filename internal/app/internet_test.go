//go:build !nointernet

package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Rc121122/GoTeamWork/internal/remote/remotetest"
)

func TestJoinOverTheInternet(t *testing.T) {
	region := remotetest.Relay(t)
	hostApp, _ := newTestApp(t)
	hostApp.opts.RemoteRegion = region
	info, err := hostApp.StartHost("Rick's Mac")
	if err != nil {
		t.Fatal(err)
	}
	if info.Internet || info.InternetInvite != "" {
		t.Fatalf("internet sharing should start off: %+v", info)
	}
	info, err = hostApp.SetInternetSharing(true)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Internet || !strings.HasSuffix(info.InternetInvite, "#"+info.JoinCode) {
		t.Fatalf("invite = %q", info.InternetInvite)
	}
	if _, err := hostApp.JoinOwnHost("Rick"); err != nil {
		t.Fatal(err)
	}
	room, err := hostApp.CreateRoom("Team")
	if err != nil {
		t.Fatal(err)
	}

	guest, guestRT := newTestApp(t)
	// A tunnel address without the code is not enough.
	addrOnly, _, _ := strings.Cut(info.InternetInvite, "#")
	if _, err := guest.Connect(ConnectRequest{Address: addrOnly, Name: "Ann"}); err == nil {
		t.Fatal("joined over the internet without the join code")
	}
	sess, err := guest.Connect(ConnectRequest{Address: info.InternetInvite, Name: "Ann"})
	if err != nil {
		t.Fatal(err)
	}
	if !sess.Internet || sess.Fingerprint != info.Fingerprint {
		t.Fatalf("session = %+v", sess)
	}
	guestRT.waitFor(t, "online", func(r recorded) bool {
		cs, ok := r.data.(ConnectionState)
		return r.name == EventConnection && ok && cs.State == "online"
	})
	if err := guest.RequestJoin(room.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := hostApp.ApproveJoin(room.ID, sess.User.ID); err != nil {
		t.Fatal(err)
	}

	// A folder goes through the tunnel like on the LAN, live.
	src := t.TempDir()
	payload := bytes.Repeat([]byte("over the internet "), 200_000)
	os.WriteFile(filepath.Join(src, "notes.txt"), payload, 0o644)
	shared, err := hostApp.ShareFiles([]string{filepath.Join(src, "notes.txt")})
	if err != nil {
		t.Fatal(err)
	}
	paths, err := guest.Download(shared.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(paths[0]); err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("downloaded %d bytes, err %v", len(got), err)
	}

	// Rejoining later needs only the address: the key and code are remembered.
	guest.Disconnect()
	if _, err := guest.Connect(ConnectRequest{Address: addrOnly, Name: "Ann again"}); err != nil {
		t.Fatalf("rejoin over the internet: %v", err)
	}
	guest.Disconnect()

	// A new invite locks the old address out.
	info2, err := hostApp.NewInternetInvite()
	if err != nil {
		t.Fatal(err)
	}
	if info2.InternetInvite == info.InternetInvite {
		t.Fatal("invite did not change")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := guest.Connect(ConnectRequest{Address: addrOnly, Name: "Ann later"})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("old invite still worked")
		}
	case <-ctx.Done():
		// Still trying to reach an address nobody answers: also a refusal.
	}

	hostApp.StopHost()
}
