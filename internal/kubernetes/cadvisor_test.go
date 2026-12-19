package kubernetes

import (
	"reflect"
	"testing"
)

func TestAppDiskReads(t *testing.T) {
	metrics := []byte(`# HELP container_fs_reads_bytes_total Cumulative count of bytes read
# TYPE container_fs_reads_bytes_total counter
container_fs_reads_bytes_total{container="app",device="/dev/sda",id="/a",image="nginx",name="x",namespace="aven",pod="web-1"} 4096 1797600000000
container_fs_reads_bytes_total{container="app",device="/dev/sdb",id="/b",image="nginx",name="x",namespace="aven",pod="web-1"} 1024 1797600000000
container_fs_reads_bytes_total{container="",device="/dev/sda",id="/pod",namespace="aven",pod="web-1"} 9999 1797600000000
container_fs_reads_bytes_total{container="app",device="/dev/sda",id="/c",namespace="other",pod="web-1"} 7 1797600000000
container_fs_writes_bytes_total{container="app",device="/dev/sda",id="/a",namespace="aven",pod="web-1"} 5 1797600000000
container_fs_reads_bytes_total{container="app",device="/dev/sda",id="/d",namespace="aven",pod="db-0"} 2.5e+06
`)
	got := appDiskReads(metrics, "aven")
	want := map[string]int64{"web-1": 5120, "db-0": 2500000}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("appDiskReads = %v, want %v", got, want)
	}
}
