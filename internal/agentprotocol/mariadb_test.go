package agentprotocol

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runWithClients는 도구 스크립트를 가짜 클라이언트만 있는 PATH에서 실행하고 클라이언트가 받은 인자를 돌려준다.
func runWithClients(t *testing.T, tool *DBTool, bins ...string) (string, error) {
	t.Helper()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not found")
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	for _, b := range bins {
		script := "#!" + sh + "\necho \"" + b + " $*\" >> \"$FAKE_LOG\"\n" +
			"case \"$*\" in *'SHOW DATABASES'*) printf 'information_schema\\nmysql\\nperformance_schema\\nsys\\naven\\nshop\\n';; esac\n"
		if err := os.WriteFile(filepath.Join(dir, b), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	grep, err := exec.LookPath("grep")
	if err != nil {
		t.Skip("grep not found")
	}
	if err := os.Symlink(grep, filepath.Join(dir, "grep")); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(sh, "-c", tool.Script)
	cmd.Env = []string{"PATH=" + dir, "FAKE_LOG=" + log}
	for k, v := range tool.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	out, err := cmd.CombinedOutput()
	b, _ := os.ReadFile(log)
	return string(b) + string(out), err
}

func TestMariaDBToolsPickTheClientInTheImage(t *testing.T) {
	c := DBCreds{User: "root", Password: "pw-secret"}
	dump, err := DBDumpTool("mariadb", "172.20.0.5", 0, c)
	if err != nil {
		t.Fatal(err)
	}
	restore, err := DBRestoreTool("mariadb", "172.20.0.5", 0, c)
	if err != nil {
		t.Fatal(err)
	}
	const conn = "-h 172.20.0.5 -P 3306 -u root"
	for _, tc := range []struct {
		name          string
		bins          []string
		dump, restore string
	}{
		// 새 MariaDB 이미지: mysql, mysqldump 이름이 없다.
		{"mariadb 11+", []string{"mariadb", "mariadb-dump"}, "mariadb-dump --skip-ssl-verify-server-cert " + conn, "mariadb --skip-ssl-verify-server-cert " + conn},
		{"both names", []string{"mariadb", "mariadb-dump", "mysql", "mysqldump"}, "mariadb-dump --skip-ssl-verify-server-cert " + conn, "mariadb --skip-ssl-verify-server-cert " + conn},
		// mysql 클라이언트는 이 옵션을 모른다.
		{"mysql names only", []string{"mysql", "mysqldump"}, "mysqldump " + conn, "mysql " + conn},
	} {
		out, err := runWithClients(t, dump, tc.bins...)
		if err != nil || !strings.Contains(out, "\n"+tc.dump+" ") || !strings.Contains(out, "--single-transaction") || !strings.HasSuffix(strings.TrimSpace(out), "--databases aven shop") {
			t.Errorf("%s dump: %v\n%s", tc.name, err, out)
		}
		if strings.Contains(out, "pw-secret") {
			t.Errorf("%s: password in argv\n%s", tc.name, out)
		}
		out, err = runWithClients(t, restore, tc.bins...)
		if err != nil || strings.TrimSpace(out) != tc.restore {
			t.Errorf("%s restore: %v\n%s", tc.name, err, out)
		}
	}
	out, err := runWithClients(t, dump)
	if err == nil || !strings.Contains(out, "client not found in image") {
		t.Errorf("no client: %v\n%s", err, out)
	}
}

func TestMariaDBHasNoPITR(t *testing.T) {
	c := DBCreds{User: "root", Password: "x"}
	if PITRSupported("mariadb") {
		t.Error("mariadb must not claim point-in-time recovery")
	}
	if _, err := DBPITRBaseTool("mariadb", "h", 0, c); err == nil || !strings.Contains(err.Error(), "mariadb") {
		t.Errorf("base: %v", err)
	}
	if _, err := DBPITRRestoreTool("mariadb", "h", 0, c, PITRRestoreOpts{}); err == nil {
		t.Error("restore must fail")
	}
}
