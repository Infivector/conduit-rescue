package rescue

import (
	"errors"
	"time"
)

// The limits the count and the scan share, in one place.
const (
	// DefaultDays is the window length when none is given.
	DefaultDays = 30
	// SameReset is how close two resets are for their lines to be one limit.
	SameReset = 5 * time.Minute
	// MaxReaders caps how many session files are read at once. The pool is the CPU count up to
	// this cap: more readers than this add memory and gain little, since the files are read from
	// one disk.
	MaxReaders = 8
)

// The screen limits.
const (
	// DefaultWidth is the width a screen is laid out for when the terminal gives none.
	DefaultWidth = 80
	// MinWidth is the narrowest width a screen is laid out for. A narrower terminal wraps it.
	MinWidth = 40
	// MinFolderWidth is the narrowest the list's folder column is cut to.
	MinFolderWidth = 8
	// TitleChars is how long a request shown by the titles option may be.
	TitleChars = 60
	// KeyLength is how many characters a session key starts at. A longer key is used only
	// when two sessions in one list would share one.
	KeyLength = 6
	// JSONVersion is the version of the --json output. Raise it when a field changes meaning
	// or goes away. A new field does not need a new version.
	JSONVersion = 1
	// dayLayout shows a local day, as "Thu 12 Dec".
	dayLayout = "Mon 2 Jan"
)

// CommandName is the command the screens tell a person to run.
const CommandName = "conduit-rescue"

// The words the screens print, in one place so the wording can be changed and reviewed
// together.
const (
	textWindow       = "Last %d days on this machine"
	textHeadAgent    = "Agent"
	textHeadSessions = "Sessions"
	textHeadLimits   = "Usage limits"
	textHeadCutOff   = "Cut off mid-task"
	textHeadLocked   = "Locked out"

	textByModel     = "%s usage limits by model: %s."
	textAlsoSeen    = "Also seen: %s. Not counted above."
	textNoReset     = "%s gave no reset time, so %s no locked-out time."
	textStillLocked = "Still locked out: %s. Counted up to now."
	textFiguresOnly = "%s's own usage figures show a limit was reached, but its session files hold no usage limit line. This version of %s may not record it, so limits may be missing here."
	textNotCounted  = "Not counted: %s."
	textNotRead     = "Not read in this version: %s."
	textLogsStart   = "%s logs here start on %s, so its figures cover %s."
	textLogsToday   = "%s logs here start on %s, so its figures cover under a day."
	textDay         = "day"
	textDays        = "days"
	textUnreadable  = "%s: %s could not be read, so %s not counted."
	textFile        = "session file"
	textFiles       = "session files"
	textItIs        = "it is"
	textTheyAre     = "they are"

	textSummaryHits  = "Hit a usage limit %s. %s cut off mid-task."
	textSessionWas   = "session was"
	textSessionsWere = "sessions were"
	textSummaryNone  = "Hit a usage limit %s. No work was cut off mid-task."
	textSummaryLock  = "Locked out for %s in all. That includes nights: it runs from each stop to the reset time the agent gave, or to the next reply when one came sooner."
	textNoLimits     = "No usage limits in the last %d days for %s."

	textSeeList = "See the sessions cut off mid-task: %s list"
	textLocal   = "Read from the session logs on this machine. Nothing was sent over the network."
	textConduit = "Switch agents mid-task without the terminal: Conduit, infivector.com/products/conduit"

	reasonMissing    = "not found on this machine"
	reasonUnreadable = "its folder could not be read"
	reasonNoWording  = "its logs name no usage limit"

	textDryHead = "Would read, from the last %d days on this machine:"
	textDryTail = "Nothing was read. Run without --dry-run to count."

	textListHead     = "Cut off mid-task in the last %d days, newest first"
	textListNone     = "No session is waiting to be continued."
	textListHeadNum  = "#"
	textListHeadKey  = "Key"
	textListHeadFold = "Folder"
	textListHeadStop = "Stopped"
	textListHeadRes  = "Resets"
	textListGone     = "(gone)"
	textListCanGo    = "%s can be continued."
	textListGoneNote = "%s %s a folder that is gone or not known."
	textListPicked   = "%s picked up again later %s not shown. Add --all to see %s."
	textListAll      = "%s picked up again later %s marked picked up."
	textResetNone    = "not given"
	textResetPassed  = "passed"
	textResetToday   = "%s today"
	textFolderNone   = "unknown"
	textPickedMark   = "picked up"
)

// The resume limits.
const (
	// HandoverKeep is how long a handover the command wrote is kept. The files hold
	// conversation text, so each run deletes the older ones.
	HandoverKeep = 7 * 24 * time.Hour
	// GitTimeout bounds each git read of a folder's change.
	GitTimeout = 10 * time.Second
	// handoverFolder is the folder under the command's cache folder that holds handovers.
	handoverFolder = "handovers"
	// handoverPrefix starts the name of each handover folder the command makes. A folder is
	// deleted only when its whole name has this command's shape.
	handoverPrefix = "handover-"
	// handoverStamp is the time format in a handover folder's name, in UTC.
	handoverStamp = "20060102-150405"
	// gitBinary is the program the change is read with.
	gitBinary = "git"
)

// The words the resume screens print.
const (
	textResumeSame      = "Continue this session in %s"
	textResumeOther     = "Continue this session in %s"
	textResumeAgent     = "Agent"
	textResumeFrom      = "From"
	textResumeFolder    = "Folder"
	textResumeStopped   = "Stopped"
	textResumeHandover  = "Handover"
	textResumeOwn       = "%s continues its own session. No handover is written."
	textResumeStillHeld = "The usage limit holds until %s, so it may stop again at once. Another model of %s may still work."
	textResumeProvider  = "%s will read a record of the earlier conversation, so that text goes to %s's provider."
	textResumeSecrets   = "Known secret shapes were removed from the record. This cannot catch every secret."
	textResumeKeep      = "This command deletes handover files older than %d days the next time you continue a session in another agent."
	textResumePickedUp  = "This session was picked up again after the limit. It continues from its latest message."
	textResumeUnknown   = "The change in the folder could not be read (%s). The handover says so."
	textResumeEnvKept   = "%s is already set, so %s keeps your value and will ask before it reads the handover folder."
	textResumeCommand   = "The command, to paste into a terminal yourself:"
	textResumeTypeIt    = "%s takes no first message on its command line. After it opens, paste this line:"
	textResumeAsk       = "Start it now? [y/N] "
	textResumeNotRun    = "Nothing was started."
	textResumeNoTTY     = "Nothing was started: this is not a terminal. Run the command above yourself."

	reasonNoRepo    = "not a git repository, or git could not read it"
	reasonNoCommit  = "the repository has no commit to compare with"
	reasonNoGit     = "git was not found"
	reasonGitTimout = "git took too long"
	reasonPromisor  = "the repository is a partial clone, which could fetch while it is read"
	reasonFilter    = "the repository names a filter this command cannot turn off"
	reasonWorktree  = "the repository keeps its files in another folder"
)

// Why a session cannot be continued.
var (
	ErrNoSuchSession  = errors.New("no session with that number or key in the list")
	ErrFolderGone     = errors.New("that session's folder is gone or not known")
	ErrNotTarget      = errors.New("that agent cannot be continued by this command")
	ErrNotInstalled   = errors.New("that agent is not installed on this machine")
	ErrNoSessionRef   = errors.New("that session's id was not recorded, so it cannot be resumed")
	ErrBadSessionRef  = errors.New("that session's id does not have its agent's own shape, so it is not passed on")
	ErrUnsafeFolder   = errors.New("that session's folder name holds a control character, so its command cannot be shown safely")
	ErrUnsafeHandover = errors.New("the handover folder is not this command's own")
	// ErrUnsafeHandoverPath is a handover folder whose path the screens could not print as it
	// is, from a cache folder whose name holds a control character.
	ErrUnsafeHandoverPath = errors.New("the handover folder's path holds a control character, so it cannot be shown safely")
)

// The words the command itself prints: its help, its errors and its dry run of resume.
const (
	textHelp = `Usage:
  %[1]s                      count the usage limits in your agents' logs
  %[1]s list                 the sessions a limit cut off mid-task
  %[1]s resume <# or key>    continue one of them
  %[1]s hook <agent>         for agent plugins: read a hook event on standard input

Options:
  --days N       how many days back to count, %[2]d by default, at most %[3]d
  --json         the first screen as JSON, for scripts
  --share        the first screen as plain text to post
  --all          list: also the sessions picked up again later
  --titles       list: add the first line of each request
  --to <agent>   resume: continue in another agent, by name
  --print        resume: show the command to paste and start no agent
  --dry-run      say what it would read, write and run. Writes and runs nothing
  --help         this help
  --version      the version

Exit codes:
  %[4]d  done, or you answered no
  %[5]d  could not do it
  %[6]d  wrong usage
  When resume starts an agent, the agent's own exit code.

It reads the session logs on this machine and sends nothing over the network.
`

	textNotInstalled  = "not installed"
	textUnknownAgent  = "There is no agent called %s. It can continue in %s."
	textUnknownVerb   = "There is no command called %s. Run %s --help to see them."
	textUnknownFlag   = "There is no option %s. Run %s --help to see them."
	textFlagNotHere   = "The option %s does not apply to %s."
	textFlagNeedsArg  = "The option %s needs a value."
	textFlagNoArg     = "The option %s takes no value."
	textBadDays       = "--days takes a whole number of days from 1 to %d."
	textTwoOutputs    = "Choose only one of %s."
	textResumeNeeds   = "Name the session to continue: resume and its number or key from %s list."
	textExtraArgs     = "Too many words after %s: %s."
	textErrNoSuch     = "No session with that number or key in the list. Run %s list to see them."
	textErrNotInstall = "%s is not installed on this machine."
	textErrOther      = "Something went wrong and nothing was started."
	textErrScanFailed = "No agent's log folder could be read."
	textErrNoHome     = "Your home folder could not be found, so no log folder could be found."
	textErrStart      = "The agent could not be started."
	textReading       = "Reading the session logs..."

	textDryResumeHead     = "Would continue this session in %s"
	textDryResumeScan     = "To find the session, the session logs %s --dry-run counts were read."
	textDryResumeRead     = "Read the session in full:"
	textDryResumeWrite    = "Write the handover, in new folders made owner only:"
	textDryIfMissing      = "(if missing)"
	textDryResumeNoDelete = "Delete no old handover."
	textDryResumeDelete   = "Delete these handovers, older than %d days:"
	textDryResumeGit      = "Run git in %s, reading only:"
	textDryResumeAgent    = "Ask first, then on a yes run:"
	textDryResumeTail     = "Only the session logs were read. Nothing was written or run. Run without --dry-run to continue."
)
