// Package notify는 이벤트를 알림 채널(webhook, Slack, Discord, Telegram, 이메일)과 사용자 알림함으로 보낸다.
// 외부로 나가는 HTTP 요청은 SSRF 방지(Guard)를 거치고, 실패하면 백오프로 다시 보내며, 채널마다 전달 기록을 남긴다.
package notify

import (
	"path"
	"regexp"
)

// KnownKinds는 이벤트 버스가 내는 kind 목록이다(구독 UI와 문서용; 구독 패턴은 이 목록 밖의 kind도 받을 수 있다).
// 새 이벤트를 내면 여기에도 넣는다(kinds_test.go가 코드에서 내는 kind와 비교한다).
var KnownKinds = []string{
	"project.created", "project.moved",
	"environment.created", "environment.deleted", "environment.synced", "environment.preview_created", "environment.preview_deleted",
	"environment.config_applied", "environment.config_ownership",
	"environment.preview_comment_failed",
	"service.created", "service.updated", "service.deleted", "service.restarted", "service.stopped", "service.offline",
	"service.unhealthy", "service.recovered", "service.sleeping", "service.woke", "service.exec", "service.scaled",
	"variables.updated", "domain.added", "domain.renamed", "domain.login_enabled", "domain.login_disabled", "domain.login_updated", "domain.cert_expiring", "domain.cert_invalid",
	"tcp_proxy.enabled", "tcp_proxy.updated", "tcp_proxy.allowlist_updated", "deploykey.created",
	"deployhook.created", "deployhook.rotated", "deployhook.revoked", "gitconnection.created", "gitconnection.rotated", "gitconnection.deleted", "template.deployed",
	"stack.applied", "stack.deleted", "stack.redeploy",
	"member.added", "member.removed",
	"deploy.requested", "deploy.waiting", "deploy.skipped", "deploy.started", "deploy.live", "deploy.failed", "deploy.crashed", "deploy.rollback",
	"deploy.approval_required", "deploy.approved", "deploy.rejected", "deploy.frozen", "deploy.freeze_overridden", "environment.protection_updated",
	"cron.started", "cron.succeeded", "cron.failed",
	"volume.created", "volume.near_limit", "volume.limit_exceeded",
	"backup.done", "backup.restored", "backup.restore_failed", "volume.backup.failed",
	"dbbackup.done", "dbbackup.failed", "dbbackup.restored", "dbbackup.restore_failed", "dbbackup.verified", "dbbackup.verify_failed", "dbbackup.verify_skipped",
	"database.query", "database.edit",
	"pitr.enabled", "pitr.restart", "pitr.base_done", "pitr.base_failed", "pitr.restored", "pitr.restore_failed", "pitr.fork",
	"database.ha.converted", "database.ha.scaled", "database.ha.reverted", "database.ha.switchover", "database.ha.failover",
	"postgres.pooling.deploying", "postgres.pooling.enabled", "postgres.pooling.updated", "postgres.pooling.failed", "postgres.pooling.removed",
	"postgres.upgrade.started", "postgres.upgrade.succeeded", "postgres.upgrade.failed", "postgres.upgrade.reverting",
	"postgres.upgrade.reverted", "postgres.upgrade.revert_failed",
	"alert.firing", "alert.resolved", "alert.backup_stale", "alert.backup_recovered", "usage.threshold_reached",
	"usage.limit_reached", "usage.unsuspended", "usage.resumed",
	"node.unavailable", "node.disk_low", "node.disk_critical", "node.data_cap_warning", "node.data_cap_reached",
	"image.updated", "image.update_failed", "aven.update_available",
	"bucket.upload", "bucket.delete",
	"sandbox.create", "sandbox.destroy", "sandbox.fork", "sandbox.checkpoint", "sandbox.shell", "sandbox.expire",
	"serverbackup.done", "serverbackup.failed", "serverbackup.stale",
	"notification.test",
}

var patternRe = regexp.MustCompile(`^[a-z0-9_.*]{1,100}$`)

// ValidPattern은 구독 패턴(정확한 kind, "deploy.*", "*")인지 본다.
func ValidPattern(p string) bool {
	if !patternRe.MatchString(p) {
		return false
	}
	_, err := path.Match(p, "x")
	return err == nil
}

// Match는 kind가 패턴 중 하나에 맞는지 본다. "*"는 점을 포함한 아무 문자열이다("deploy.*"는 "deploy.failed"에 맞는다).
// 백업 실패 이벤트는 예전 이름 backup.failed로도 본다: 문서와 화면이 그 이름을 안내했지만 실제로는 나온 적이 없어서,
// "backup.failed"나 "backup.*"를 구독한 채널이 실패를 받지 못했다.
func Match(patterns []string, kind string) bool {
	return match(patterns, kind) || ((kind == "volume.backup.failed" || kind == "dbbackup.failed") && match(patterns, "backup.failed"))
}

func match(patterns []string, kind string) bool {
	for _, p := range patterns {
		if p == kind {
			return true
		}
		if ok, err := path.Match(p, kind); err == nil && ok {
			return true
		}
	}
	return false
}
