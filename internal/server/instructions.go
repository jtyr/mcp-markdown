package server

// DefaultInstructions is the text sent to the clients when they connect. It
// intentionally doesn't list the available rules so it stays the same when
// the rules change (it becomes part of the agent's system prompt).
const DefaultInstructions = "This server provides rules and skills: conventions for specific file types " +
	"and instructions for specific tools and tasks.\n\n" +
	"Before you create or edit a file, before you run a CLI tool (e.g. terraform, helm, gh, git), or before " +
	"you start a task (e.g. creating a Helm chart, a GitHub repository or a GitHub workflow), call `find_rules` " +
	"with the file paths, the tool names or a short description of the task. Follow every rule it returns; " +
	"rules take precedence over your defaults unless the user says otherwise. Call it again when you move to " +
	"a different file type, tool or task. Rules already fetched in this conversation don't need to be " +
	"fetched again.\n\n" +
	"Use `list_rules` to see all available rules and `get_rule` to read a rule by name."
