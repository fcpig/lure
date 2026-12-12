package arena

import _ "embed"

// basicWebServerSource is maintained and reviewed with Lure. AI-generated
// questions provide only scenario.json; they can never replace this code.
//
//go:embed assets/basic_web.py
var basicWebServerSource string

// fileDownloadServerSource is a fixed, deliberately small landing page for
// attachment challenges.  File bytes are never embedded in ConfigMaps.
//
//go:embed assets/file_download.py
var fileDownloadServerSource string
