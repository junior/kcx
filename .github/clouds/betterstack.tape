# Better Stack, through a profile, for docs/clouds.md:
# bash .github/clouds/record.sh betterstack
# In 83 columns kcx's two long lines break between words. The line on the sample comes
# after the profile, which would push it off the screen.
Set Width 890
Set Height 620
Source .github/clouds/look.tape

Type "cat ~/.config/kcx/profiles/betterstack.toml"
Enter
Sleep 5s
Type "# web is a sample cluster; with yours, sign in first: betterstack signin"
Enter
Sleep 800ms
Type "kcx run web -- kubectl get namespaces"
Enter
Wait+Screen /kube-system/
Sleep 2s
Type "kcx run web -- kubectl delete namespace shop"
Enter
Sleep 5s
