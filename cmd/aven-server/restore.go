package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"

	"github.com/turin-dev/aven/internal/platform"
	"github.com/turin-dev/aven/internal/s3"
	"github.com/turin-dev/aven/internal/selfhost"
	"github.com/turin-dev/aven/internal/serverbackup"
)

const restoreUsage = `usage: aven-server restore --file PATH [options]
       aven-server restore --s3-endpoint URL --s3-bucket NAME [--object KEY | --list] [options]

Restores the control plane (database, keys, agent CA) from an encrypted server backup made by the
dashboard (Admin, DB backups). Stop aven-server first. Everything is downloaded, decrypted and
verified before any file in the data directory changes, and the previous files are kept in
<data>/pre-restore-<time>/.

S3 credentials are read from AVEN_RESTORE_S3_ACCESS_KEY and AVEN_RESTORE_S3_SECRET_KEY, or from
AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY. The recovery passphrase is read from --passphrase-file
or AVEN_RESTORE_PASSPHRASE.

`

// restoreHTTP는 S3 요청에 쓰는 클라이언트다(nil이면 s3 패키지의 기본값, 테스트용).
var restoreHTTP *http.Client

// restoreMain은 `aven-server restore`다. 서버를 띄우지 않고 Docker나 DB 서버도 쓰지 않는다.
func restoreMain(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("aven-server restore", flag.ContinueOnError)
	fs.SetOutput(stderr)
	file := fs.String("file", "", "read the backup from a local .avenbak file")
	endpoint := fs.String("s3-endpoint", "", "S3 endpoint, e.g. https://s3.eu-central-1.amazonaws.com")
	region := fs.String("s3-region", "us-east-1", "S3 region")
	bucket := fs.String("s3-bucket", "", "S3 bucket")
	prefix := fs.String("s3-prefix", "", "path prefix of the backup destination")
	object := fs.String("object", "", "full object key (default: the newest server backup under the prefix)")
	list := fs.Bool("list", false, "list the server backups in the bucket and exit")
	dataDir := fs.String("data", "", "data directory (default: AVEN_DATA, also from the env file, else "+platform.DefaultDataDir()+")")
	masterKey := fs.String("master-key", "", "master.key of the backed-up server, for backups made without a recovery passphrase (default: master.key in the data directory)")
	passFile := fs.String("passphrase-file", "", "file with the recovery passphrase, - for standard input")
	replace := fs.Bool("replace", false, "replace an existing installation in the data directory (its files are kept)")
	verify := fs.Bool("verify-only", false, "check the backup and the key without changing the installation")
	fs.Usage = func() {
		fmt.Fprint(stderr, restoreUsage)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	usage := func(msg string) int {
		fmt.Fprintln(stderr, "aven-server restore:", msg)
		fmt.Fprintln(stderr, "Run 'aven-server restore -h' for the options.")
		return 2
	}
	fromS3 := *endpoint != "" || *bucket != ""
	switch {
	case fs.NArg() > 0:
		return usage(fmt.Sprintf("unexpected argument %q", fs.Arg(0)))
	case (*file != "") == fromS3:
		return usage("give either --file or --s3-endpoint with --s3-bucket")
	case fromS3 && (*endpoint == "" || *bucket == ""):
		return usage("--s3-endpoint and --s3-bucket go together")
	case *list && !fromS3:
		return usage("--list needs --s3-endpoint and --s3-bucket")
	}
	// 신호로 바로 죽으면 복호화한 DB와 키가 든 임시 디렉터리가 남는다. SSH가 끊길 때 오는 SIGHUP도 받는다(nohup이면 무시한다).
	signals := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) {
		signals = append(signals, syscall.SIGHUP)
	}
	ctx, stop := signal.NotifyContext(context.Background(), signals...)
	defer stop()
	fail := func(err error) int {
		fmt.Fprintln(stderr, "aven-server restore:", err)
		switch {
		case errors.Is(err, serverbackup.ErrExisting):
			fmt.Fprintln(stderr, "Nothing was changed. Pass --replace to restore over it; the current files are moved to a pre-restore-* directory.")
		case errors.Is(err, serverbackup.ErrServerRunning):
			fmt.Fprintln(stderr, "Nothing was changed. Stop it with 'systemctl stop aven-server' (or 'docker stop aven-server') and run this again.")
		case errors.Is(err, serverbackup.ErrNeedPassphrase):
			fmt.Fprintln(stderr, "Pass it with --passphrase-file or AVEN_RESTORE_PASSPHRASE.")
		case errors.Is(err, serverbackup.ErrNeedMasterKey), errors.Is(err, serverbackup.ErrWrongMasterKey):
			fmt.Fprintln(stderr, "Pass the copy you saved with --master-key PATH.")
		}
		return 1
	}

	dir, err := "", error(nil)
	if !*list {
		if dir, err = restoreDataDir(*dataDir); err != nil {
			return fail(err)
		}
	}
	var src io.ReadCloser
	if *file != "" {
		if src, err = os.Open(*file); err != nil {
			return fail(err)
		}
	} else {
		c := &s3.Client{Endpoint: strings.TrimRight(*endpoint, "/"), Region: *region, Bucket: *bucket, HTTP: restoreHTTP}
		c.AccessKey, c.SecretKey = restoreCredentials()
		if c.AccessKey == "" || c.SecretKey == "" {
			return usage("set AVEN_RESTORE_S3_ACCESS_KEY and AVEN_RESTORE_S3_SECRET_KEY")
		}
		key := *object
		if key == "" || *list {
			objs, err := c.List(ctx, objectPrefix(*prefix))
			if err != nil {
				return fail(fmt.Errorf("list the bucket: %w", err))
			}
			if *list {
				sort.Slice(objs, func(i, j int) bool { return objs[i].Key > objs[j].Key })
				for _, o := range objs {
					fmt.Fprintf(stdout, "%12d  %s\n", o.Size, o.Key)
				}
				return 0
			}
			keys := make([]string, 0, len(objs))
			for _, o := range objs {
				keys = append(keys, o.Key)
			}
			if key, err = serverbackup.Latest(keys); err != nil {
				return fail(err)
			}
		}
		fmt.Fprintln(stdout, "Backup:", key)
		if src, err = c.Get(ctx, key); err != nil {
			return fail(fmt.Errorf("download %s: %w", key, err))
		}
	}
	defer src.Close()

	opt := serverbackup.RestoreOptions{DataDir: dir, Replace: *replace, VerifyOnly: *verify,
		Warn: func(msg string) { fmt.Fprintln(stderr, "warning:", msg) }}
	if opt.Keys.Passphrase, err = restorePassphrase(*passFile, stdin); err != nil {
		return fail(err)
	}
	keyPath := *masterKey
	if keyPath == "" {
		keyPath = filepath.Join(dir, "master.key")
	}
	if k, err := serverbackup.LoadMasterKey(keyPath); err == nil {
		opt.Keys.MasterKey = k
	} else if *masterKey != "" || !errors.Is(err, os.ErrNotExist) && opt.Keys.Passphrase == "" {
		return fail(err)
	}

	res, err := serverbackup.Restore(ctx, src, opt)
	if err != nil {
		return fail(err)
	}
	fmt.Fprintf(stdout, "Verified: made %s on %s by aven-server %s, %d files, master key ID %s\n",
		res.Manifest.CreatedAt.Format("2006-01-02 15:04 UTC"), res.Manifest.Hostname, res.Manifest.AvenVersion, len(res.Manifest.Files), res.Header.MasterKeyID)
	if !res.HasAgentCA {
		fmt.Fprintln(stdout, "The backup has no agent CA. Region nodes have to join again with a new token.")
	}
	if *verify {
		fmt.Fprintln(stdout, "The backup can be restored with these keys. Nothing was changed.")
		return 0
	}
	fmt.Fprintln(stdout, "Restored to", dir)
	if res.PreviousDir != "" {
		fmt.Fprintln(stdout, "The previous files are in", res.PreviousDir)
	}
	if res.EnvFile != "" {
		fmt.Fprintf(stdout, "The saved settings are in %s. Compare them with %s before you start the server.\n", res.EnvFile, platform.DefaultEnvFile())
	}
	fmt.Fprintln(stdout, "Scheduled server backups are paused until the owner reviews and saves them in Admin, DB backups.")
	if runtime.GOOS == "windows" {
		fmt.Fprintln(stdout, "Next: Start-Service AvenServer")
	} else {
		fmt.Fprintln(stdout, "Next: systemctl start aven-server")
	}
	return 0
}

func objectPrefix(prefix string) string {
	if p := strings.Trim(prefix, "/"); p != "" {
		return p + "/" + serverbackup.ObjectDir + "/"
	}
	return serverbackup.ObjectDir + "/"
}

// restoreDataDir은 서버와 같은 데이터 디렉터리를 찾는다. 셸에서 부르면 systemd가 읽는 env 파일의 AVEN_DATA가
// 환경에 없으므로 그 파일도 본다: 다른 곳에 복원하고 성공했다고 말하지 않게 한다.
func restoreDataDir(arg string) (string, error) {
	dir := arg
	if dir == "" {
		dir = platform.Env("DATA")
	}
	if dir == "" {
		f, err := selfhost.ReadEnvFile(platform.DefaultEnvFile())
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("read AVEN_DATA from the env file: %w (or pass --data)", err)
		}
		if err == nil {
			dir = strings.Trim(f.Values()["AVEN_DATA"], `"'`)
		}
	}
	if dir == "" {
		dir = platform.DefaultDataDir()
	}
	return filepath.Abs(dir)
}

func restoreCredentials() (access, secret string) {
	if a, s := platform.Env("RESTORE_S3_ACCESS_KEY"), platform.Env("RESTORE_S3_SECRET_KEY"); a != "" || s != "" {
		return a, s
	}
	return os.Getenv("AWS_ACCESS_KEY_ID"), os.Getenv("AWS_SECRET_ACCESS_KEY")
}

// restorePassphrase는 복구 암호를 읽는다. 명령줄 인자로는 받지 않는다(프로세스 목록과 셸 기록에 남는다).
func restorePassphrase(path string, stdin io.Reader) (string, error) {
	if path == "" {
		return platform.Env("RESTORE_PASSPHRASE"), nil
	}
	r := stdin
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return "", err
		}
		defer f.Close()
		r = f
	}
	b, err := io.ReadAll(io.LimitReader(r, 4096))
	if err != nil {
		return "", err
	}
	p := strings.TrimRight(string(b), "\r\n")
	if p == "" {
		return "", errors.New("the passphrase is empty")
	}
	return p, nil
}
