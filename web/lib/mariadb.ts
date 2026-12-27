/** One shell argument, quoted only when it has to be. */
const arg = (v: string) => (/^[A-Za-z0-9_.:@%+=,/-]+$/.test(v) ? v : "'" + v.replace(/'/g, "'"+'"\'"'+"'") + "'");

/** The `mariadb` command line for a mysql:// URL. The client takes no URL, so the parts become options. */
export function mariadbCommand(url: string): string {
  let u: URL;
  try {
    u = new URL(url);
    const [user, password, db] = [u.username, u.password, u.pathname.replace(/^\//, "")].map(decodeURIComponent);
    const parts = ["mariadb", "-h", arg(u.hostname)];
    if (u.port) parts.push("-P", u.port);
    if (user) parts.push("-u", arg(user));
    if (password) parts.push(arg("-p" + password));
    if (db) parts.push(arg(db));
    return parts.join(" ");
  } catch {
    return "mariadb"; // an unresolved reference: nothing to split yet
  }
}
