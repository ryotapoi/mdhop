package core

import (
	"github.com/ryotapoi/mdhop/internal/disk"
	"github.com/ryotapoi/mdhop/internal/mutation"
)

func applyPreparedFileRewrites(prepared []preparedFileRewrite) (map[int64]fileSignature, []mutation.RewriteBackup, []mutation.RollbackFailure, error) {
	if len(prepared) == 0 {
		return nil, nil, nil, nil
	}
	vaultPath := prepared[0].vaultPath
	rewrites := plannedFileRewrites(prepared)
	if err := mutation.ValidateRewrites(disk.FromOS(vaultPath), rewrites); err != nil {
		return nil, nil, nil, err
	}
	written, backups, err := mutation.WriteRewrites(rewrites)
	signatures := make(map[int64]fileSignature, len(written))
	for id, info := range written {
		signatures[id] = signatureOf(info)
	}
	if err != nil {
		return nil, nil, mutation.RestoreBackupFiles(disk.FromOS(vaultPath), backups), err
	}
	return signatures, backups, nil, nil
}
