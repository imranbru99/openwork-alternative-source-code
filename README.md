# Onionskin: open source Openwork alternative in Go

**See the folder as it will be, before anything moves.** Onionskin puts folders of ordinary files in order on your own computer: it sorts, renames, finds doubles, collects figures into a table and fills in letters. You see every change beforehand, cross out what you do not want, and can take a whole run back. A self-hosted server adds shared recipes, rules and language models for a team.

![A plan: old names, new names and the reasons](docs/screenshots/program-plan.jpg)

Openwork is a desktop app in which an agent works on the files of a person who works with documents, not code. Onionskin serves the same people in another way: most of the work is done by rules that give the same result every time, and a language model is optional. A model can only propose. It never moves a file.

## What it does

- **Sort and rename** by name, type and age, or by what stands inside: the date, the sender, the number of an invoice.
- **Set doubles aside.** Files with the same contents are moved to a folder of their own. Names that only look like old versions are put to you as questions.
- **Collect values into a table** from CSV, XLSX, DOCX, PDF and text files. Each cell knows its page, line or cell, and amounts are added up exactly.
- **Fill in letters** from a table, one document for each row. Empty fields are pointed out first.
- **Compare** two documents or two folders.
- **Look over a folder:** what is large, old or there twice.
- **Repeat a job** while the program is open. What is unsure waits for you.

## Why you can trust it with a folder

| What happens | What Onionskin does |
| --- | --- |
| A file changes after the plan was made | It is left alone, and the report says so |
| A new file has taken the place | It is not written over |
| Two files want the same name | You see it in the plan |
| The computer stops in the middle | The journal knows each step. Go on, or take it all back |
| You want everything as it was | One button. Files you changed since then are kept |
| A link leads out of the folder | It is not followed |
| "04/05/2026" can be April or May | You are asked |
| A file holds instructions for a model | They are text. An answer can only become a proposal |

Onionskin has no job that deletes one of your files. It removes only files it has written itself, when you take a run back and they were not changed since.

## Screenshots

| Values with their place | After a run |
| --- | --- |
| ![Table](docs/screenshots/program-table.jpg) | ![Run](docs/screenshots/program-run.jpg) |

| Two versions of a contract | A look over the folder |
| --- | --- |
| ![Comparison](docs/screenshots/program-compare.jpg) | ![Overview of a folder](docs/screenshots/program-overview.jpg) |

**A recipe waits for a second person**

![Approval of a recipe](docs/screenshots/recipe.jpg)

| A shared report | Costs and ceilings |
| --- | --- |
| ![Report](docs/screenshots/report.jpg) | ![Costs](docs/screenshots/costs.jpg) |

| Overview of the team | Rules for every computer |
| --- | --- |
| ![Overview](docs/screenshots/dashboard.jpg) | ![Rules](docs/screenshots/rules.jpg) |

| Team and roles | Billing |
| --- | --- |
| ![Team](docs/screenshots/team.jpg) | ![Billing](docs/screenshots/billing.jpg) |

| Home page | Administration |
| --- | --- |
| ![Home](docs/screenshots/home.jpg) | ![Administration](docs/screenshots/admin.jpg) |

| Phone: home page | Phone: a recipe |
| --- | --- |
| ![Home page on a phone](docs/screenshots/phone-home.jpg) | ![Recipe on a phone](docs/screenshots/phone-recipe.jpg) |

## The program for your computer

Build it from this repository. The result is one file without other parts. It needs no account and no server.

```bash
go build -o onionskin ./cmd/onionskin
./onionskin -example "Marlow Event Hire"
./onionskin
```

The second line writes a folder with 22 invented files to try things on. The third opens the program in your browser. Choose the folder there, press **Sort and rename**, and look at the plan. The page answers only to your own computer and only to the browser it was opened in.

For Windows and macOS:

```bash
GOOS=windows GOARCH=amd64 go build -o onionskin.exe ./cmd/onionskin
GOOS=darwin GOARCH=arm64 go build -o onionskin-mac ./cmd/onionskin
```

Plans, journals and kept old files are in a folder of the program, for example `~/.config/onionskin`. Set `ONIONSKIN_HOME` for another place.

Folder rules say what a job may not touch:

| Rule | Meaning |
| --- | --- |
| never | The file is not even looked at |
| read | It stays where it is and as it is |
| private | Nothing about it goes to a language model, not even its name |

## The team server

The server has no way to read your folders or to start a job. To connect, open **Team** in the program, type the address of the server, and type the code it shows on the website under **Computers**.

- **Recipes.** A job that worked, with its questions. Somebody writes a version, somebody else approves it, and an earlier one can be put back.
- **Rules.** They hold on every connected computer, also when the server cannot be reached. They can only make things stricter.
- **Models.** Keys stay on the server. The program shows the full text of a question before it goes out. The server passes it on without keeping it, and keeps the answer, encrypted, for ten minutes, so that a lost connection does not lead to a second paid question.
- **Costs.** The most a question can cost is set aside before it is sent, so many questions at once cannot pass a person's ceiling.
- **Reports.** What was done, sent only when you press the button, with or without names of files.

Your own programs can read reports and propose recipes. Create a key under **API keys** first:

```bash
curl http://127.0.0.1:8080/api/v1/reports \
  -H "Authorization: Bearer $API_KEY"

curl -X POST http://127.0.0.1:8080/api/v1/recipes \
  -H "Authorization: Bearer $API_KEY" \
  -d '{"kind":"sort","title":"Pictures by month","about":"For the shared camera","only":["Camera/**"],
       "sort":{"rules":[{"type":"pictures","to":"Pictures/{year}-{month}"}]}}'
```

## Business features in every workspace

| Area | What is included |
| --- | --- |
| Public site | Home, features, pricing, about, FAQ, blog, contact, status, API docs, terms, privacy, sitemap |
| Accounts | Sign-up, sign-in, password reset, device list, rate limits |
| Teams | Several workspaces per user, email invitations, seat limits |
| Billing | Plans with enforced limits, invoices, manual payment approval, Stripe Checkout with signed webhooks |
| Support | Ticket threads between customers and staff |
| API | REST API, scoped keys (read-only or read and write), 120 requests a minute per key |
| Data | Search, filters and CSV export for rules, models, connections and costs |
| Administration | Users, workspaces, invoices, support desk, messages, blog, email log, audit log, settings |
| Live updates | Notifications over server-sent events |

## Roles

| Role | Access |
| --- | --- |
| Owner | Everything in the workspace, including plan and payments |
| Manager | Rules, connections, models, ceilings, approval of recipes, team, API keys, all computers, activity log |
| Editor | Ask models through the server, write recipes for approval, share reports and comment |
| Viewer | Read reports, rules and recipes, connect a computer, use the recipes there and share reports. No questions to models |
| Support (platform) | Users and workspaces (read), tickets, contact messages |
| Administrator (platform) | The whole installation |

## Quick start

You need Go 1.27 or newer, or Docker.

```bash
git clone https://github.com/imranbru99/openwork-alternative-source-code.git
cd openwork-alternative-source-code
go run . -demo
```

Open http://127.0.0.1:8080 and sign in with `owner@demo.test` and `demo-pass-2026`. The same password works for `admin@`, `support@`, `manager@`, `editor@` and `viewer@demo.test`. The `-demo` flag is for local testing only.

### Production

```bash
cp .env.example .env
# set BASE_URL, ADMIN_EMAIL and ADMIN_PASSWORD in .env
docker compose up -d --build
```

Put a reverse proxy with HTTPS in front of port 8080 and set `TRUST_PROXY=true` in `.env`, so that limits count each visitor and not the proxy. The proxy has to add the visitor's address to `X-Forwarded-For`, and port 8080 should be reachable only through it. Back up the `data` volume: it holds the database and the encryption key.

## Connecting a language model

You do not need one. If you want proposals for rules, places, unsure values or letters, Onionskin works with any service that speaks the chat completions protocol, rented or on your own machine.

For yourself alone, add the address under **Language models** in the program. For a team, add the address and the key under **Connections** on the server, then the model with its size and prices under **Models**.

Keys on the server are stored encrypted with AES-GCM. On your own computer they are in a file only you can read.

To let workspaces use a model on a private address, set `ALLOW_PRIVATE_NETWORK=true`. It is off by default so that users cannot reach your internal network.

## Technology

- Go with the standard library HTTP server, router and templates
- SQLite in WAL mode through a pure Go driver, so there is no CGO and no separate database
- Server-rendered pages with a small amount of plain JavaScript, no front-end build step
- One binary with every template and asset embedded
- PBKDF2 password hashing, cross-origin request protection, content security policy, private-address blocking for outgoing requests

```
main.go              start-up and shutdown of the server
cmd/onionskin        the program for your computer
internal/local       its pages, answered only to the own computer
internal/tree        reading and moving inside the chosen folder only, folder rules
internal/job         jobs, plans, tables, letters
internal/work        runs, journal, taking back
internal/doc         CSV, XLSX, DOCX and text files
internal/pdf         text of PDF files
internal/value       amounts, dates and words with their place
internal/link        connection to the team server
internal/platform    accounts, roles, billing, support, administration, module engine
internal/agent       model client and network safety
internal/app         computers, model relay, costs, recipes, reports
web                  templates, styles, scripts
```

Run the checks with `go vet ./... && go test ./...`.

## Known limits

- The program was run and tested on Linux. It compiles for macOS and Windows, and the names those systems do not allow are avoided, but it was not run there.
- It was tested with a stand-in for a language model, not with a commercial service. How good proposals are depends on the model.
- A scanned PDF without a text layer cannot be read, because there is no character recognition. Old DOC and XLS files are sorted by name, type and age, but not read. Files over 40 MB are not opened, and only the first 300 pages of a PDF are read.
- Letters are filled in as DOCX or plain text, not as PDF. Tables are written as XLSX or CSV.
- To compare two folders, both have to be inside the chosen folder.
- Repeated jobs run only while the program is open.
- A model can be asked for unsure values only in files where at least one value was found.
- Folder rules and the setting "names only" are kept by the program on each computer. The server cannot check them, and somebody who changes the source code can go around them.
- Whoever can sign in as you on your computer can read the records of the program, with names of files and kept old versions. They are not encrypted.
- In a folder that a sync service keeps equal on several computers, let only one computer do a job at a time. This was not tested.
- One server process per database. SQLite suits small and medium teams, not multi-server clusters.
- Paid plans last one month and are renewed by a new payment. There is no automatic card renewal.
- The Docker files are provided as a starting point and were not run in the release checks.
- Stripe and email need your own accounts and keys. Test them with your credentials before launch.
- The terms and privacy pages are templates and need legal review.

## License

[MIT](LICENSE)

## Notice

Onionskin is an independent project, written from scratch. It is not connected with Openwork or its makers and contains none of their code or artwork. The name Openwork is used only to say what kind of software this is an alternative to.

## Contact

Built and maintained by **Imran Ahmed**. For custom development, installation, integrations or a tailored version of this project:

- Contact: https://imrandev.bd/contact
- Website: https://imrandev.bd
- GitHub: https://github.com/imranbru99
