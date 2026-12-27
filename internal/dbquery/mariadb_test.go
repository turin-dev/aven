package dbquery

import (
	"strings"
	"testing"
)

func TestMariaDBCommand(t *testing.T) {
	tg := Target{Kind: "mariadb", Vars: map[string]string{"MARIADB_ROOT_PASSWORD": "pw-secret", "MARIADB_DATABASE": "aven"}}
	c, err := tg.ReadOnlySQL("SELECT 1")
	if err != nil {
		t.Fatal(err)
	}
	env := strings.Join(c.Env, "\n")
	for _, w := range []string{"MYSQL_PWD=pw-secret", "DBNAME=aven", "DBUSER=root", "DBPORT=3306", "DBINIT=SET SESSION TRANSACTION READ ONLY"} {
		if !strings.Contains(env, w) {
			t.Errorf("env lacks %s:\n%s", w, env)
		}
	}
	script := c.Cmd[len(c.Cmd)-1]
	if strings.Contains(script, "pw-secret") || !strings.Contains(script, "command -v mariadb || command -v mysql") || !strings.Contains(script, "*/mariadb) set -- \"$@\" --skip-ssl-verify-server-cert") {
		t.Errorf("script:\n%s", script)
	}
	if !Supported("mariadb") || !IsSQL("mariadb") {
		t.Error("mariadb must be browsable as SQL")
	}
}
