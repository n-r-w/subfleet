# Git blame in the Web Workbench File Viewer

While reading a file, a developer may need to know who last changed a particular line. The File Viewer shows the line but not its Git attribution, so the developer has to look it up elsewhere.

## Initial scope

For a line in a tracked text file, let the reader see the author of the commit that Git attributes to that line without leaving the file. Distinguish uncommitted changes from committed lines so that local edits are not attributed to a previous author.
