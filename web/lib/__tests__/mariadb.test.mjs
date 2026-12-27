import test from "node:test";
import assert from "node:assert/strict";
import { mariadbCommand } from "@/lib/mariadb";

test("mariadb command splits the URL into options", () => {
  assert.equal(mariadbCommand("mysql://root:s3cret@mariadb.production.aven.internal:3306/aven"), "mariadb -h mariadb.production.aven.internal -P 3306 -u root -ps3cret aven");
});

test("mariadb command quotes shell characters and survives unresolved references", () => {
  assert.equal(mariadbCommand("mysql://root:a%24b%27c@h:3306/my%20db"), `mariadb -h h -P 3306 -u root '-pa$b'"'"'c' 'my db'`);
  assert.equal(mariadbCommand("mysql://${{MYSQLUSER}}@${{MYSQLHOST}}:${{MYSQLPORT}}/x"), "mariadb");
  assert.equal(mariadbCommand(""), "mariadb");
});
