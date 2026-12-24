// Package sessionlog reads what an agent's own CLI records about a session: the conversation
// entries, the limit failures it flagged and the reset times they state. It holds only pure
// functions over text, times and files. It links no network package, no process runner, no
// database driver and no agent declaration.
//
// Every fact that differs by agent reaches it as a row passed in by the caller. The engine
// builds its rows from the agent declarations. Code that cannot import the declarations uses
// the generated copy of the same rows.
package sessionlog
