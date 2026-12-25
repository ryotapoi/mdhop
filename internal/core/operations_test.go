package core

import "github.com/ryotapoi/mdhop/internal/linkmodel"

func Build(vaultPath string, locations ...Locations) (*BuildResult, error) {
	return BuildWithOptions(vaultPath, BuildOptions{}, nil, locations...)
}

func BuildFull(vaultPath string, locations ...Locations) (*BuildResult, error) {
	return BuildWithOptions(vaultPath, BuildOptions{Full: true}, nil, locations...)
}

func BuildWithRecovery(vaultPath string, full bool, notify func(*InterruptedMutation), locations ...Locations) (*BuildResult, error) {
	return BuildWithOptions(vaultPath, BuildOptions{Full: full}, notify, locations...)
}

func BuildWithMode(vaultPath string, full bool, mode *linkmodel.WikilinkMode, notify func(*InterruptedMutation), locations ...Locations) (*BuildResult, error) {
	return BuildWithOptions(vaultPath, BuildOptions{Full: full, WikilinkMode: mode}, notify, locations...)
}

func Migrate(vaultPath string) (*BuildResult, error) {
	return MigrateWithRecovery(vaultPath, nil)
}

func Add(vaultPath string, opts AddOptions, locations ...Locations) (*AddResult, error) {
	return WithIndexMutation(vaultPath, selectedLocations(locations), func(m *IndexOperations) (*AddResult, error) { return m.Add(opts) })
}

func Delete(vaultPath string, opts DeleteOptions, locations ...Locations) (*DeleteResult, error) {
	return WithIndexMutation(vaultPath, selectedLocations(locations), func(m *IndexOperations) (*DeleteResult, error) { return m.Delete(opts) })
}

func Disambiguate(vaultPath string, opts DisambiguateOptions, locations ...Locations) (*DisambiguateResult, error) {
	return WithIndexMutation(vaultPath, selectedLocations(locations), func(m *IndexOperations) (*DisambiguateResult, error) { return m.Disambiguate(opts) })
}

func Move(vaultPath string, opts MoveOptions, locations ...Locations) (*MoveResult, error) {
	return WithIndexMutation(vaultPath, selectedLocations(locations), func(m *IndexOperations) (*MoveResult, error) { return m.Move(opts) })
}

func MoveDir(vaultPath string, opts MoveDirOptions, locations ...Locations) (*MoveDirResult, error) {
	return WithIndexMutation(vaultPath, selectedLocations(locations), func(m *IndexOperations) (*MoveDirResult, error) { return m.MoveDir(opts) })
}

func MoveTemplate(vaultPath string, opts MoveTemplateOptions, locations ...Locations) (*MoveDirResult, error) {
	return WithIndexMutation(vaultPath, selectedLocations(locations), func(m *IndexOperations) (*MoveDirResult, error) { return m.MoveTemplate(opts) })
}

func Update(vaultPath string, opts UpdateOptions, locations ...Locations) (*UpdateResult, error) {
	return WithIndexMutation(vaultPath, selectedLocations(locations), func(m *IndexOperations) (*UpdateResult, error) { return m.Update(opts) })
}

func Set(vaultPath string, opts SetOptions, locations ...Locations) (*SetResult, error) {
	return WithSetMutation(vaultPath, selectedLocations(locations), opts.File, func(operation SetOperation) (*SetResult, error) { return operation.Set(opts) })
}

func withConfiguredVault[T any](vaultPath string, locations []Locations, operation func(ConfiguredVault) (T, error)) (T, error) {
	configured, err := LoadVaultConfig(vaultPath, selectedLocations(locations))
	if err != nil {
		var none T
		return none, err
	}
	return operation(configured)
}

func PlanAdd(vaultPath string, opts AddOptions, locations ...Locations) (*AddResult, error) {
	return withConfiguredVault(vaultPath, locations, func(v ConfiguredVault) (*AddResult, error) { return v.PlanAdd(opts) })
}

func PlanMove(vaultPath string, opts MoveOptions, locations ...Locations) (*MoveResult, error) {
	return withConfiguredVault(vaultPath, locations, func(v ConfiguredVault) (*MoveResult, error) { return v.PlanMove(opts) })
}

func PlanMoveDir(vaultPath string, opts MoveDirOptions, locations ...Locations) (*MoveDirResult, error) {
	return withConfiguredVault(vaultPath, locations, func(v ConfiguredVault) (*MoveDirResult, error) { return v.PlanMoveDir(opts) })
}

func PlanMoveTemplate(vaultPath string, opts MoveTemplateOptions, locations ...Locations) (*MoveDirResult, error) {
	return withConfiguredVault(vaultPath, locations, func(v ConfiguredVault) (*MoveDirResult, error) { return v.PlanMoveTemplate(opts) })
}

func Status(vaultPath string, locations ...Locations) (*StatusResult, error) {
	return withConfiguredVault(vaultPath, locations, ConfiguredVault.Status)
}

func InitMeta(vaultPath string, opts InitMetaOptions, locations ...Locations) (*InitMetaResult, error) {
	return withConfiguredVault(vaultPath, locations, func(v ConfiguredVault) (*InitMetaResult, error) { return v.InitMeta(opts) })
}

func MetaValidate(vaultPath string, opts MetaValidateOptions, locations ...Locations) (*MetaValidateResult, error) {
	return withConfiguredVault(vaultPath, locations, func(v ConfiguredVault) (*MetaValidateResult, error) { return v.MetaValidate(opts) })
}
