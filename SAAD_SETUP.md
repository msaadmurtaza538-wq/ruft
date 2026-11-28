# Setup guide: Saad (repository owner)

**Muhammad Saad Murtaza (543326)**

Saad owns the RUFT repository on GitHub. Follow these steps in order. Afrasyab cannot
start his guide until Step 7 is done.

**Already done (28 November 2026):**

- Python 3.12.11 and Git 2.56.1 installed
- Folder `C:\Ruft` created
- Pilot run, results saved, first commit made (commit c15a956)

---

## Step 1: Save the three guide files

Save these files into `C:\Ruft`, next to `ruft_pilot.py`:

- `README.md` (replace the old one if asked)
- `SAAD_SETUP.md`
- `AFRASYAB_SETUP.md`

## Step 2: Open a command window in the folder

1. Open File Explorer and go to `C:\Ruft`.
2. Click the address bar at the top.
3. Type `cmd` and press **Enter**.

A black window opens, already inside `C:\Ruft`. Use this window for every command below.

## Step 3: Commit the guide files

Type each line and press **Enter** after each:

```
git add README.md SAAD_SETUP.md AFRASYAB_SETUP.md
```
```
git commit -m "Add README and setup guides"
```

## Step 4: Make a GitHub account

Skip this step if you already have one.

1. Go to **github.com** and click **Sign up**.
2. Use your university or personal email.
3. Verify the email GitHub sends you.

Note your **GitHub username**: you need it in Step 6, and Afrasyab needs it too.

## Step 5: Create an empty repository on GitHub

1. On github.com, click **+** (top right), then **New repository**.
2. Repository name: `ruft`
3. Select **Private**.
4. **Leave every box unticked:** no README, no .gitignore, no license.
5. Click **Create repository**.

## Step 6: Upload the folder to GitHub

In the command window, run these one at a time. Replace `YOUR-USERNAME` with your
GitHub username:

```
git branch -M main
```
```
git remote add origin https://github.com/YOUR-USERNAME/ruft.git
```
```
git push -u origin main
```

On this first push a browser window opens: **sign in to GitHub and click Authorize**.

## Step 7: Check it worked

Refresh the repository page on GitHub. You should see six files:

- `README.md` (also shown formatted below the file list)
- `SAAD_SETUP.md`
- `AFRASYAB_SETUP.md`
- `ruft_pilot.py`
- `pilot_results.csv`
- `pilot_summary.txt`

Take a screenshot of this page.

## Step 8: Add Afrasyab as a collaborator

1. In the repository, click **Settings** (top menu).
2. In the left menu, click **Collaborators**.
3. Click **Add people**.
4. Type Afrasyab's GitHub username and click **Add**.

Add the supervisor the same way if they ask for access.

## Step 9: Tell Afrasyab to start

Send him two things:

1. Your GitHub username (he needs it in his Step 6).
2. A message that the invitation has been sent and he can start `AFRASYAB_SETUP.md`.

## Step 10: Get Afrasyab's results after he pushes

When Afrasyab says he has finished, run this in your command window:

```
git pull
```

An `afrasyab_run` folder appears in `C:\Ruft` with his results. Open
`afrasyab_run\pilot_summary.txt` and compare his medians with yours. Similar numbers mean
the pilot is reproducible.

---

## From now on: daily routine

Before starting work:
```
git pull
```
After finishing work:
```
git add .
git commit -m "Short description of what changed"
git push
```

---

## If something goes wrong

| Error message | Fix |
|---|---|
| `remote origin already exists` | `git remote set-url origin https://github.com/YOUR-USERNAME/ruft.git` |
| `failed to push some refs` or `rejected` | Run `git pull`, then `git push` again |
| `Permission denied` or `403` | Windows: Control Panel, then Credential Manager, then Windows Credentials. Remove `git:https://github.com` and push again |
| `src refspec main does not match any` | Step 3 was skipped. Run Step 3, then Step 6 again |
| `LF will be replaced by CRLF` | Only a warning. Ignore it |
| `nothing to commit` | The files are already committed. Go to the next step |

If you see any other red error text, take a screenshot before trying anything else.
