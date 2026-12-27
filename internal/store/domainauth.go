package store

import "context"

// DomainAuthChanges는 인스턴스 설정과 함께 저장할 basic auth 해시다(호스트 → bcrypt 해시, ""이면 지운다).
type DomainAuthChanges map[string]string

// UpdateInstanceConfigAuth는 설정과 도메인 basic auth 해시를 한 트랜잭션으로 쓴다. 설정 저장이 실패하면(자원 한도, 호스트
// 중복 등) 예전 해시도 그대로 남는다. 해시만 먼저 바뀌면 설정에는 basic auth가 있는데 비밀번호가 없거나 다른 상태가 된다.
func (s *Store) UpdateInstanceConfigAuth(ctx context.Context, in *Instance, auth DomainAuthChanges) error {
	return s.Tx(ctx, func(tx *Store) error {
		if err := tx.UpdateInstanceConfig(ctx, in); err != nil {
			return err
		}
		for host, hash := range auth {
			var err error
			if key := DomainAuthKey(in.ID, host); hash == "" {
				err = tx.DeleteSetting(ctx, key)
			} else {
				err = tx.SetSetting(ctx, key, hash)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}
