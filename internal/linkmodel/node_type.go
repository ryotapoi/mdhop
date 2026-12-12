package linkmodel

type NodeType string

const (
	NodeTypeNote    NodeType = "note"
	NodeTypeAsset   NodeType = "asset"
	NodeTypePhantom NodeType = "phantom"
	NodeTypeTag     NodeType = "tag"
)
