# Update system with two shimmed updaters (custom entries of updaters.json):
# a REAL run (no --dryrun), safe because every program it can start is a shim
# that only logs. The system update (yay -Syu with its menu-closing flags) runs
# first, then each updater; the summary lists them all as done.
# Driven by e2e/run.sh (scratch HOME, shimmed PATH, REAL_RUN=1).

Output e2e/update-updaters-dryrun.txt

Set Shell "bash"
Set Width 1100
Set Height 650
Set FontSize 16
Set TypingSpeed 25ms

Hide
Type "XDG_DATA_HOME=$HOME/.local/share XDG_CONFIG_HOME=$HOME/.config XDG_RUNTIME_DIR=$HOME/run ./archmaid --dryrun"
Enter
Sleep 1.5s
Show

# Menu row 4 (Update system) -> "Update the system?" -> yes.
Down 4
Sleep 400ms
Enter
Sleep 800ms
Type "y"
Sleep 4s

# Summary -> menu -> quit.
Enter
Sleep 400ms
Type "q"
Sleep 500ms
