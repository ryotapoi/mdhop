package core

import (
	"github.com/ryotapoi/mdhop/internal/indexdb"
	"github.com/ryotapoi/mdhop/internal/mutation"
)

// PlanAdd prepares notes for addition without changing the vault or index.
func PlanAdd(vaultPath string, opts AddOptions, locations ...Locations) (*AddResult, error) {
	return (ConfiguredVault{vaultPath: vaultPath, locations: locations}).PlanAdd(opts)
}

// PlanAdd uses the configuration selected for this command.
func (v ConfiguredVault) PlanAdd(opts AddOptions) (*AddResult, error) {
	vaultPath, locations := v.vaultPath, v.locations
	indexFiles, err := resolveIndexFiles(vaultPath, locations...)
	if err != nil {
		return nil, err
	}
	record, err := mutation.ReadInterruptedMutation(indexFiles.dbPath.Disk())
	if err != nil {
		return nil, err
	}
	if record != nil {
		return nil, record
	}
	db, err := indexdb.CopyForAdd(diskPathFromOS(vaultPath), indexFiles.dbPath.Disk())
	if err != nil {
		return nil, err
	}
	defer db.Close()

	plan, err := prepareAdd(db, vaultPath, opts, indexFiles, v.loadConfig)
	if err != nil {
		return nil, err
	}
	if err := mutation.ValidateRewrites(diskPathFromOS(vaultPath), plan.rewrites); err != nil {
		return nil, err
	}
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	oldLinks, err := readBasenameLinks(tx)
	if err != nil {
		return nil, err
	}
	signatures := make(map[int64]fileSignature, len(plan.rewrites))
	for _, rewrite := range plan.rewrites {
		signature := signatureOf(rewrite.Info)
		signature.size = int64(len(rewrite.Content))
		signatures[*rewrite.SourceID] = signature
	}
	if err := plan.writeIndex(tx, signatures); err != nil {
		return nil, err
	}
	nextLinks, err := readBasenameLinks(tx)
	if err != nil {
		return nil, err
	}
	plan.result.Retargeted = retargetedLinks(oldLinks, nextLinks, nil)
	if plan.result.Retargeted == nil {
		plan.result.Retargeted = []RetargetedLink{}
	}
	return &plan.result, nil
}
