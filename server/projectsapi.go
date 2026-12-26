package server

import (
	"net/http"

	"preflight/core"
)

// How the projects are described in /openapi.json, from the types they answer with.

func projectBody(what any) map[string]any {
	return map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": reflectSchema(what)}}}
}

var projectID = []any{map[string]any{"name": "id", "in": "path", "required": true, "description": "The project's id, which is the id of its session", "schema": map[string]any{"type": "string"}}}

func projectRefusals(also map[string]any) map[string]any {
	also["400"] = jsonAnswer("Malformed request body, or content without a canvas or a workload (error_code: invalid_request_body)", reflectSchema(errorBody{}))
	also["422"] = jsonAnswer("A field is missing or cannot be used; fields says which and why (error_code: invalid_project)", reflectSchema(projectRefusal{}))
	return also
}

func noProject() map[string]any {
	return jsonAnswer("No such project (error_code: project_not_found)", reflectSchema(errorBody{}))
}

func projectsAPI() map[string]any {
	return map[string]any{
		"get": map[string]any{
			"summary":     "The projects, the one changed last first",
			"description": "parts are what is drawn and where, for a small picture. A session that is no project is not listed. The list names every project, so a web page may use /projects only from the host this server is on.",
			"responses": map[string]any{
				"200": jsonAnswer("The projects", reflectSchema([]ProjectSummary{})),
				"403": jsonAnswer("The request comes from a web page of another host (error_code: other_origin). The same goes for every method below /projects", reflectSchema(errorBody{})),
			},
		},
		"post": map[string]any{
			"summary":     "Make a project",
			"description": "content holds the drawing, the workload with the project's name, regions and ranges, and where each part stands. It is kept as it was sent, with every field this server does not know. id may be left out. A link to an app that looks as if it held a password is not stored: left_out names it.",
			"requestBody": projectBody(ProjectRequest{}),
			"responses": projectRefusals(map[string]any{
				"201": jsonAnswer("The project, at revision 1", reflectSchema(Project{})),
				"409": jsonAnswer("There is another project with this id (error_code: project_exists)", reflectSchema(errorBody{})),
			}),
		},
	}
}

func projectAPI() map[string]any {
	return map[string]any{
		"get": map[string]any{
			"summary":    "One project with all it holds",
			"parameters": projectID,
			"responses":  map[string]any{"200": jsonAnswer("The project", reflectSchema(Project{})), "404": noProject()},
		},
		"put": map[string]any{
			"summary":     "Save a project",
			"parameters":  projectID,
			"description": "revision is the one the project was read at. A project that has another one by now is not written over: the answer is 409 and has the project as it is. Sending again what is stored already is answered as saved.",
			"requestBody": projectBody(ProjectRequest{}),
			"responses": projectRefusals(map[string]any{
				"200": jsonAnswer("The project at its new revision", reflectSchema(Project{})),
				"404": noProject(),
				"409": jsonAnswer("The project was changed somewhere else; project is the one of now (error_code: project_changed)", reflectSchema(projectRefusal{})),
			}),
		},
		"delete": map[string]any{
			"summary":     "Delete a project with its tests, reports, scenarios and accepted warnings",
			"parameters":  projectID,
			"description": "It cannot be brought back. Its local run is stopped.",
			"responses":   map[string]any{"204": map[string]any{"description": "Deleted"}, "404": noProject()},
		},
	}
}

func checkProjectAPI() map[string]any {
	return map[string]any{"post": map[string]any{
		"summary":     "What is wrong with a project's name, regions and ranges, and what each range has room for",
		"description": "For a form while it is filled in. Nothing is stored. The workload may be incomplete.",
		"requestBody": projectBody(ProjectCheckRequest{}),
		"responses": map[string]any{
			"200": jsonAnswer("The problems by field, empty when there are none", reflectSchema(ProjectCheck{})),
			"400": jsonAnswer("Malformed request body (error_code: invalid_request_body)", reflectSchema(errorBody{})),
		},
	}}
}

func moveRegionAPI() map[string]any {
	return map[string]any{"post": map[string]any{
		"summary":     "What a change of the project's region touches in its drawing",
		"description": "says is empty when nothing is drawn in the old region. change moves subnets to the same letter in the new one, and what names the region; stays says what it leaves and why. Nothing is stored.",
		"requestBody": projectBody(MoveRegionRequest{}),
		"responses": map[string]any{
			"200": jsonAnswer("The words and the change", reflectSchema(core.RegionMove{})),
			"400": jsonAnswer("Malformed request body (error_code: invalid_request_body)", reflectSchema(errorBody{})),
		},
	}}
}

// Projects adds the routes of the projects.
func Projects(mux *http.ServeMux, store *Store) {
	mux.HandleFunc("GET /projects", ListProjectsHandler(store))
	mux.HandleFunc("POST /projects", CreateProjectHandler(store))
	mux.HandleFunc("POST /projects/check", CheckProjectHandler())
	mux.HandleFunc("GET /projects/{id}", GetProjectHandler(store))
	mux.HandleFunc("PUT /projects/{id}", SaveProjectHandler(store))
	mux.HandleFunc("DELETE /projects/{id}", DeleteProjectHandler(store))
	mux.HandleFunc("POST /canvas/move-region", MoveRegionHandler())
}
