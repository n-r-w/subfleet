# Show in Files from Changes and Diff

Finding a changed file alongside its neighbors currently requires locating it manually in the project tree.

- Put **Show in Files** first in the shared Changes file menu, whether opened by right-click or the ellipsis. Keep the existing path-copy actions.
- In the diff header, place a folder button labeled **Show in Files** before the previous and next file controls. It targets the currently displayed file and closes the diff on navigation.
- Both entry points switch to **Files > Project** in the same checkout, expand the parent folders, scroll the file into view, and select it without opening a preview.
- Use the new path for renamed files. Keep the action visible as disabled with an explanatory reason when the file is deleted, outside Project Files, or Project Files is unavailable; omit it in standalone diff tabs where no Files panel exists.

[Interactive mockup](mockup.html)
