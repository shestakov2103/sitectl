package git

import (
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestCheckURL(t *testing.T) {
	good := map[string]Kind{
		"git@github.com:owner/repo.git":         KindSSH,
		"git@gitlab.example.ru:group/sub/r.git": KindSSH,
		"ssh://git@github.com/owner/repo.git":   KindSSH,
		"ssh://git@git.example.ru:2222/r.git":   KindSSH,
		"https://github.com/owner/repo.git":     KindHTTPS,
		"https://github.com/owner/repo":         KindHTTPS,
	}
	for u, want := range good {
		got, err := CheckURL(u)
		if err != nil || got != want {
			t.Errorf("%s: %v %v, want %v", u, got, err, want)
		}
	}

	bad := []string{
		"",
		"/srv/repo.git",                        // a local path: the files of the server
		"file:///etc",                          // the same
		"ext::sh -c touch% /tmp/x",             // runs a command
		"--upload-pack=touch /tmp/x",           // an option
		"-oProxyCommand=x@host:repo",           // an option for ssh
		"git@-oProxyCommand=x:repo",            // an option in the host
		"git@github.com:-repo",                 // an option in the path
		"https://user:token@github.com/o/r",    // a secret in site.yaml
		"https://token@github.com/o/r",         // the same
		"ssh://git:pass@github.com/o/r.git",    // the same
		"http://github.com/owner/repo.git",     // no TLS
		"git://github.com/owner/repo.git",      // no TLS, no auth
		"https://github.com/o/r.git?x=1",       // query
		"https://github.com/",                  // no repository
		"git@github.com:owner/../../etc",       // climbing
		"git@github.com:owner/repo.git\nfoo",   // a second line
		"https://github.com/owner/repo .git",   // a space
		"https://-github.com/owner/repo.git",   // a host that looks like an option
		"https://gith ub.com/owner/repo.git",   // a space in the host
		"git@github.com:owner/repo.git;id",     // shell
		"https://github.com/owner/$(id).git",   // shell
		"ssh://git@github.com/owner/r`id`.git", // shell
	}
	for _, u := range bad {
		if kind, err := CheckURL(u); err == nil {
			t.Errorf("%q accepted as %s", u, kind)
		}
	}
}

func TestCheckBranch(t *testing.T) {
	for _, b := range []string{"main", "master", "release/1.2", "feature-x_y", "v1.0"} {
		if err := CheckBranch(b); err != nil {
			t.Errorf("%s: %v", b, err)
		}
	}
	for _, b := range []string{"", "-f", "--upload-pack=x", "a..b", "a b", "/main", "main/", ".hidden", "x.lock",
		"a//b", "a/.b", "HEAD", "main;id", "ветка", strings.Repeat("a", 201)} {
		if err := CheckBranch(b); err == nil {
			t.Errorf("%q accepted", b)
		}
	}
}

func TestNewDeployKey(t *testing.T) {
	private, public, err := NewDeployKey("sitectl-stim")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(private), "-----BEGIN OPENSSH PRIVATE KEY-----") {
		t.Errorf("private key format: %.40s", private)
	}
	signer, err := ssh.ParsePrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	pub, comment, _, rest, err := ssh.ParseAuthorizedKey(public)
	if err != nil || comment != "sitectl-stim" || len(rest) != 0 {
		t.Fatalf("public key %q: %v %q", public, err, comment)
	}
	if string(pub.Marshal()) != string(signer.PublicKey().Marshal()) || pub.Type() != "ssh-ed25519" {
		t.Error("the public key is not the one of the private key")
	}

	_, other, _ := NewDeployKey("sitectl-stim")
	if string(other) == string(public) {
		t.Error("two keys are the same")
	}
}

func TestParseStatus(t *testing.T) {
	out := " M index.php\x00D  old.php\x00R  new name.php\x00old name.php\x00MM config/app.php\x00"
	got := ParseStatus(out)
	want := []Change{{" M", "index.php"}, {"D ", "old.php"}, {"R ", "new name.php"}, {"MM", "config/app.php"}}
	if len(got) != len(want) {
		t.Fatalf("%q", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: %q, want %q", i, got[i], want[i])
		}
	}
	if got[0].String() != "M index.php" {
		t.Errorf("String: %q", got[0].String())
	}
	if len(ParseStatus("")) != 0 {
		t.Error("empty status has changes")
	}
}
