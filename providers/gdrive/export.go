package gdrive

// workspaceExportMap maps Google Workspace MIME types to their export MIME and file extension.
var workspaceExportMap = map[string]struct {
	ExportMIME string
	Ext        string
}{
	"application/vnd.google-apps.document":     {"application/vnd.openxmlformats-officedocument.wordprocessingml.document", ".docx"},
	"application/vnd.google-apps.spreadsheet":  {"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", ".xlsx"},
	"application/vnd.google-apps.presentation": {"application/vnd.openxmlformats-officedocument.presentationml.presentation", ".pptx"},
	"application/vnd.google-apps.drawing":      {"application/pdf", ".pdf"},
	"application/vnd.google-apps.form":         {"application/pdf", ".pdf"},
	"application/vnd.google-apps.script":       {"application/json", ".json"},
}

// ExportMIMEForWorkspace returns the export MIME type and file extension for a Google Workspace
// MIME type. Returns empty strings if the MIME type is not a known Workspace type.
func ExportMIMEForWorkspace(mimeType string) (exportMIME, ext string) {
	if e, ok := workspaceExportMap[mimeType]; ok {
		return e.ExportMIME, e.Ext
	}
	return "", ""
}

// IsWorkspaceMIME reports whether mimeType is a Google Workspace document type.
func IsWorkspaceMIME(mimeType string) bool {
	_, ok := workspaceExportMap[mimeType]
	return ok
}
