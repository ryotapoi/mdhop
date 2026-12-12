package core

func walkVaultFiles(name string) bool {
	return name == dataDirName
}

func misplacedLegacyCheck(name string) bool {
	return name == dataDirName
}
