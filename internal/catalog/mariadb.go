package catalog

// mariaDB는 MariaDB 서비스 정의다. 이미지가 읽는 변수는 MARIADB_*이고, 앱이 쓰는 접속 변수는 MySQL 서비스와 같은
// 이름(MYSQLHOST, MYSQL_URL ...)과 mysql:// 스킴이다: MySQL 클라이언트와 드라이버가 그대로 붙는다.
var mariaDB = DatabaseDef{
	Kind: "mariadb", Image: "mariadb:11.8", Port: 3306, DataPath: "/var/lib/mysql",
	Variables: func(pw string) map[string]string {
		return map[string]string{
			"MARIADB_ROOT_PASSWORD": pw,
			"MARIADB_DATABASE":      "aven",
			// MySQL 8은 이미지 버전을 올리면 시스템 표를 스스로 올리지만, MariaDB 이미지는 이 값이 있을 때만 mariadb-upgrade를 실행한다.
			"MARIADB_AUTO_UPGRADE": "1",
			"MYSQLUSER":            "root",
			"MYSQLPASSWORD":        "${{MARIADB_ROOT_PASSWORD}}",
			"MYSQLDATABASE":        "${{MARIADB_DATABASE}}",
			"MYSQLHOST":            "${{AVEN_PRIVATE_DOMAIN}}",
			"MYSQLPORT":            "3306",
			"MYSQL_URL":            "mysql://${{MYSQLUSER}}:${{MYSQLPASSWORD}}@${{MYSQLHOST}}:${{MYSQLPORT}}/${{MYSQLDATABASE}}",
			"MYSQL_PUBLIC_URL":     "mysql://${{MYSQLUSER}}:${{MYSQLPASSWORD}}@${{AVEN_TCP_PROXY_DOMAIN}}:${{AVEN_TCP_PROXY_PORT}}/${{MYSQLDATABASE}}",
		}
	},
}
