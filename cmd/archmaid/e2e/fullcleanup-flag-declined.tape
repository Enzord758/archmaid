# Started with --full-cleanup (v1.4: the CLI, no TUI): its gate shows first as a [y/N] line; answered no: the run ends, nothing run, no last-run record.
# Driven by e2e/run.sh (scratch HOME, shimmed PATH).

Output e2e/fullcleanup-flag-declined.txt

Set Shell "bash"
Set Width 1100
Set Height 650
Set FontSize 16
Set TypingSpeed 25ms

Hide
Type "./archmaid --dryrun --full-cleanup"
Enter
Sleep 1.5s
Show
Sleep 800ms
Type "n"
Enter
Sleep 1s
