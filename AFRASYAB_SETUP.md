# Setup guide: Afrasyab (collaborator)

**Muhammad Afrasyab Asif (540409)**

Afrasyab joins the RUFT repository and re-runs the feasibility pilot on his own laptop.
A second, independent run on a different machine proves the result is reproducible.

**Before you start:** Saad must have finished his guide and sent you two things:

1. His **GitHub username**
2. A message that he has **invited you** to the repository

---

## Step 1: Make a GitHub account

Skip this step if you already have one.

1. Go to **github.com** and click **Sign up**.
2. Verify the email GitHub sends you.
3. Send your **GitHub username** to Saad so he can invite you.

## Step 2: Accept the invitation

Open the invitation email from GitHub, or click the bell icon on github.com, then click
**Accept invitation**.

## Step 3: Open a command window

Press the **Windows key**, type `cmd` and press **Enter**.

## Step 4: Check Python and Git

Type each line and press **Enter**:

```
python --version
```
```
git --version
```

- Python must be **3.10 or newer**.
- If either says **"not recognized"**, install it:
  - **Python:** python.org. On the first install screen, **tick "Add python.exe to
    PATH"**.
  - **Git:** git-scm.com. Keep all the default options.
- After installing, **close and reopen** the command window and check again.

## Step 5: Tell Git who you are

Do this once on your laptop. Use the email of your GitHub account:

```
git config --global user.name "Muhammad Afrasyab Asif"
```
```
git config --global user.email "your-github-email@example.com"
```
```
git config --global core.autocrlf true
```

## Step 6: Download the repository

Replace `SAADS-USERNAME` with Saad's GitHub username:

```
cd C:\
```
```
git clone https://github.com/SAADS-USERNAME/ruft.git
```
```
cd ruft
```

The first time, a browser window may open: **sign in to GitHub and click Authorize**.

You now have a folder `C:\ruft` with all the project files.

## Step 7: Run the pilot in your own folder

Running inside a separate folder keeps Saad's results from being overwritten:

```
mkdir afrasyab_run
```
```
cd afrasyab_run
```
```
python ..\ruft_pilot.py
```

It finishes in under a minute. At the end you should see:

```
SHA-256 match: 32 of 32 transfers
```

Take a screenshot of the whole window (**Windows + Shift + S**). Your results are saved in
`C:\ruft\afrasyab_run\`.

## Step 8: Upload your results to GitHub

```
cd ..
```
```
git add afrasyab_run
```
```
git commit -m "Pilot re-run on Afrasyab's laptop"
```
```
git push
```

## Step 9: Check it worked

On the repository page on GitHub:

1. An **afrasyab_run** folder now appears in the file list.
2. Click **commits** (near the top of the file list): you should see your commit and
   Saad's commits.

Tell Saad you are done and send him your screenshot from Step 7.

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
| `'python' is not recognized` | Reinstall Python and tick **"Add python.exe to PATH"**, or use `py` instead of `python` |
| `'git' is not recognized` | Install Git from git-scm.com, then reopen the command window |
| `Repository not found` | Check the spelling of Saad's username; make sure you accepted the invitation (Step 2) |
| `Please tell me who you are` | Step 5 was skipped. Do Step 5, then repeat the command |
| `failed to push some refs` or `rejected` | Run `git pull`, then `git push` again |
| `Permission denied` or `403` | Windows: Control Panel, then Credential Manager, then Windows Credentials. Remove `git:https://github.com` and push again |
| `destination path 'ruft' already exists` | The repository is already downloaded. Run `cd C:\ruft` and go to Step 7 |
| `LF will be replaced by CRLF` | Only a warning. Ignore it |

If you see any other red error text, take a screenshot and send it to Saad before trying
anything else.
