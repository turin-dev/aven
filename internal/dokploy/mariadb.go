package dokploy

// Dokploy의 MariaDB는 앱 사용자(databaseUser/databasePassword)와 root(databaseRootPassword)의 비밀번호가 따로 있다.
// aven의 MYSQL_URL과 백업은 root를 쓰고, 앱 사용자는 이미지의 MARIADB_USER/MARIADB_PASSWORD로 만든다.

// adminPassword는 aven이 관리용으로 쓰는 계정의 비밀번호다.
func adminPassword(db *Database) string {
	if db.Kind == "mariadb" {
		return db.RootPassword
	}
	return db.Password
}

// mariadbAppUser는 이미지가 만들 앱 사용자가 있는지다(이미지는 MARIADB_USER=root를 거부한다).
func mariadbAppUser(db *Database) bool {
	return db.DatabaseUser != "" && db.DatabaseUser != "root" && db.Password != ""
}

// dbPasswordVar는 연결 문자열의 user/pass가 이 DB의 비밀번호일 때 그 값을 담은 변수 이름이다(아니면 빈 문자열).
func dbPasswordVar(db *Database, user, pass string) string {
	if db.Kind == "mariadb" {
		switch {
		case user == "root" && pass == db.RootPassword:
			return "MARIADB_ROOT_PASSWORD"
		case mariadbAppUser(db) && user == db.DatabaseUser && pass == db.Password:
			return dbVars[db.Kind].password
		}
		return ""
	}
	if pass == db.Password {
		return dbVars[db.Kind].password
	}
	return ""
}
