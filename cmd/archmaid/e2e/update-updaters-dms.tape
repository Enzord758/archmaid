# Update system with the DMS plugins updater (one git plugin, one hand-made): a
# REAL run (no --dryrun), safe because every program it can start is a shim
# that only logs. The system update (yay -Syu) runs first, then dms: asked for
# the git plugin only; the hand-made one is a skipped row.
# Driven by e2e/run.sh (scratch HOME, shimmed PATH, REAL_RUN=1).

Output e2e/update-updaters-dms.txt

Set Shell "bash"
Set Width 1100
Set Height 650
Set FontSize 16
Set TypingSpeed 25ms

Hide
Type "XDG_DATA_HOME=$HOME/.local/share XDG_CONFIG_HOME=$HOME/.config XDG_RUNTIME_DIR=$HOME/run ./archmaid"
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
