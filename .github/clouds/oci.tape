# Oracle OKE, for docs/clouds.md: bash .github/clouds/record.sh oci
Set Width 920
Set Height 430
Source .github/clouds/look.tape

Type "# sample clusters; with yours, set up oci first: oci setup bootstrap"
Enter
Sleep 800ms
Type "kcx cloud oci"
Enter
Wait+Screen /TAB marks/
Sleep 2s
Down
Sleep 700ms
Tab
Sleep 900ms
Tab
Sleep 1500ms
Enter
Wait+Screen /kcx NAME switches/
Sleep 1500ms
Type "kcx web"
Enter
Wait+Screen /switched to web/
Sleep 1s
Type "kubectl get nodes"
Enter
Sleep 4s
