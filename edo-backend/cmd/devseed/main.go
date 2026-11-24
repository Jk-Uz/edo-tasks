// Command devseed fills an empty installation with demo data, for development and demos:
// the Committee's structure with two subordinate organisations, about twenty people in
// every role, the reference lists, custom fields, and some thirty tasks in every state a
// task can be in — on time, near the deadline, due today, overdue, returned, completed on
// time and late, reopened, recurring with past instances, waiting for a decision — with
// real files attached, and the deadline jobs run once so notifications are there to read.
//
//	DEMO_PASSWORD=... EDO_ADMIN_LOGIN=admin EDO_ADMIN_PASSWORD=... go run ./cmd/devseed
//
// It uses the server's configuration (configs/, DB_* variables), applies pending
// migrations, creates the first administrator if needed, and refuses to touch an
// installation that already has an organisation.
//
// Every task goes through the real services, so numbers, statuses, history and
// notifications are exactly what the system would produce. A task that should look older
// is then moved back in time as a whole: its deadline, history, entries and notifications
// together. Development only: every demo person gets the same password.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/xuri/excelize/v2"

	"edo-backend/internal/auth"
	"edo-backend/internal/config"
	"edo-backend/internal/customfield"
	"edo-backend/internal/db"
	"edo-backend/internal/file"
	"edo-backend/internal/history"
	"edo-backend/internal/i18n"
	"edo-backend/internal/job"
	"edo-backend/internal/migrations"
	"edo-backend/internal/org"
	"edo-backend/internal/reference"
	"edo-backend/internal/response"
	"edo-backend/internal/task"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "devseed:", err)
		os.Exit(1)
	}
}

// must and must0 keep the scenario readable: any failure stops the whole seed.
func must[T any](v T, err error) T {
	must0(err)
	return v
}

func must0(err error) {
	if err == nil {
		return
	}
	var ae *response.AppError
	if errors.As(err, &ae) {
		panic(fmt.Errorf("%s %v %v", ae.Code, ae.Params, ae.Err))
	}
	panic(err)
}

func ptr[T any](v T) *T { return &v }

func names(uz, cyr, ru string) i18n.Text { return i18n.Text{"uz": uz, "uz-Cyrl": cyr, "ru": ru} }

type person struct {
	id int64
	p  *auth.Principal
}

type seeder struct {
	ctx    context.Context
	pool   *pgxpool.Pool
	admin  int64
	today  time.Time
	pw     string
	refs   *reference.Service
	fields *customfield.Service
	orgs   *org.Service
	tasks  *task.Service
	files  *file.Service
	people map[string]*person
}

func run() (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	pw := os.Getenv("DEMO_PASSWORD")
	if len(pw) < 10 {
		return errors.New("set DEMO_PASSWORD (at least 10 characters): every demo person gets it")
	}
	dir := os.Getenv("CONFIG_DIR")
	if dir == "" {
		dir = "configs"
	}
	cfg, err := config.Load(dir, os.Getenv("APP_PROFILE"))
	if err != nil {
		return err
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, cfg.Datasource.URL())
	if err != nil {
		return err
	}
	defer pool.Close()

	runner, err := migrations.New(ctx, pool, cfg.Datasource.Schema)
	if err != nil {
		return err
	}
	err = runner.Up(ctx)
	runner.Close()
	if err != nil {
		return err
	}

	audit := history.NewAudit(pool)
	authSvc := must(auth.NewService(pool, cfg.Auth, audit, nil, nil))
	must0(authSvc.BootstrapAdmin(ctx))
	s := &seeder{ctx: ctx, pool: pool, pw: pw, people: map[string]*person{}}
	err = pool.QueryRow(ctx,
		`select e.id from role_assignment r join employee e on e.id = r.employee_id
		  where r.role = 'ADMIN' and e.status = 'ACTIVE' order by e.id limit 1`).Scan(&s.admin)
	if errors.Is(err, pgx.ErrNoRows) {
		return errors.New("no administrator: set EDO_ADMIN_LOGIN and EDO_ADMIN_PASSWORD")
	}
	if err != nil {
		return err
	}
	var hasOrg bool
	must0(pool.QueryRow(ctx, `select exists (select 1 from organization)`).Scan(&hasOrg))
	if hasOrg {
		fmt.Println("The installation already has an organisation; nothing done. Seed an empty database.")
		return nil
	}
	must0(pool.QueryRow(ctx, `select edo_today()`).Scan(&s.today))

	s.refs = reference.NewService(pool, audit)
	s.fields = customfield.NewService(pool, audit)
	s.orgs = org.NewService(pool, audit, auth.HashPassword)
	s.tasks = task.NewService(pool, audit, s.fields)
	store, err := file.NewStorage(ctx, cfg.Files)
	if err != nil {
		return err
	}
	s.files = file.NewService(pool, store, nil, audit)

	s.seed()
	// The morning jobs once, as the server would run them: overdue notices, reminders and
	// the givers' digests, so the notification centre has something to show.
	jobs := job.NewRunner(pool)
	must(jobs.Overdue(ctx))
	must(jobs.Reminders(ctx))
	must(jobs.GiverDigest(ctx))
	s.report()
	return nil
}

// ---------- helpers ----------

func (s *seeder) ref(kind, code string, n i18n.Text, order int) int64 {
	return must(s.refs.Create(s.ctx, s.admin, kind, "uz", reference.Input{Code: &code, Name: n, SortOrder: &order})).ID
}

func (s *seeder) who(login string) *person {
	p, ok := s.people[login]
	if !ok {
		panic("unknown demo person " + login)
	}
	return p
}

// hire registers a person, appoints them and gives them roles.
func (s *seeder) hire(login, fullName string, unit, position int64, since string, roles ...org.RoleInput) {
	e := must(s.orgs.CreateEmployee(s.ctx, s.admin, "uz", org.EmployeeInput{FullName: &fullName, Login: &login, Password: &s.pw}))
	must(s.orgs.AddEmployment(s.ctx, s.admin, e.ID, "uz", org.EmploymentInput{UnitID: unit, PositionID: position, StartDate: since}))
	p := &auth.Principal{EmployeeID: e.ID, FullName: fullName, Login: login, Locale: "uz", Roles: []auth.Role{}}
	for _, r := range roles {
		must(s.orgs.AddRole(s.ctx, s.admin, e.ID, "uz", r))
		p.Roles = append(p.Roles, auth.Role{Role: r.Role, ScopeUnitID: r.ScopeUnitID})
	}
	s.people[login] = &person{id: e.ID, p: p}
}

func (s *seeder) day(offset int) string { return s.today.AddDate(0, 0, offset).Format("2006-01-02") }

func (s *seeder) eq(logins ...string) []task.ExecutorInput {
	out := []task.ExecutorInput{}
	for _, l := range logins {
		out = append(out, task.ExecutorInput{EmployeeID: s.who(l).id, Role: task.RoleEqual})
	}
	return out
}

// mc is 1-tur: one main executor and co-executors.
func (s *seeder) mc(main string, co ...string) []task.ExecutorInput {
	out := []task.ExecutorInput{{EmployeeID: s.who(main).id, Role: task.RoleMain}}
	for _, l := range co {
		out = append(out, task.ExecutorInput{EmployeeID: s.who(l).id, Role: task.RoleCo})
	}
	return out
}

type kind struct{ doc, typ, form int64 }

type opt func(*task.Input)

func custom(kv ...any) opt {
	return func(in *task.Input) {
		in.Custom = map[string]any{}
		for i := 0; i < len(kv); i += 2 {
			in.Custom[kv[i].(string)] = kv[i+1]
		}
	}
}

func recurring(rec string, interval int) opt {
	return func(in *task.Input) {
		in.Recurrence = rec
		if rec == task.RecPermanent {
			in.DueDate = nil
		}
		if rec == task.RecEveryN {
			in.IntervalDays = &interval
		}
	}
}

func basis(no, date string) opt {
	return func(in *task.Input) { in.BasisDocNo, in.BasisDocDate = no, &date }
}

// monthly is a monthly series on the given day; its first deadline follows from today (FR-007).
func monthly(day int) opt {
	return func(in *task.Input) {
		in.Recurrence, in.MonthDay, in.DueDate = task.RecMonthly, &day, nil
	}
}

// withFiles attaches basis files uploaded beforehand by the giver.
func withFiles(ids ...int64) opt {
	return func(in *task.Input) { in.FileIDs = ids }
}

// upload stores a file as the person would upload it, not yet attached to anything.
func (s *seeder) upload(login, name string, content []byte) int64 {
	return must(s.files.Upload(s.ctx, s.who(login).p, name, bytes.NewReader(content))).ID
}

// pdfDoc is a one-page PDF with a few lines of text, enough to open in any viewer.
func pdfDoc(lines ...string) []byte {
	var content strings.Builder
	content.WriteString("BT /F1 12 Tf 60 780 Td 16 TL\n")
	for _, l := range lines {
		l = strings.NewReplacer(`\`, `\\`, "(", `\(`, ")", `\)`).Replace(l)
		content.WriteString("(" + l + ") Tj T*\n")
	}
	content.WriteString("ET")
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", content.Len(), content.String()),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects))
	for i, o := range objects {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return b.Bytes()
}

// sheetDoc is an Excel workbook with one table.
func sheetDoc(rows [][]any) []byte {
	x := excelize.NewFile()
	defer x.Close()
	for i, r := range rows {
		cell, _ := excelize.CoordinatesToCellName(1, i+1)
		must0(x.SetSheetRow("Sheet1", cell, &r))
	}
	var b bytes.Buffer
	must0(x.Write(&b))
	return b.Bytes()
}

// send creates a task as the giver would, with its deadline `due` days from today.
func (s *seeder) send(by string, k kind, text string, due int, ex []task.ExecutorInput, opts ...opt) int64 {
	in := task.Input{DocTypeID: k.doc, TaskTypeID: k.typ, FormID: k.form, Text: text,
		Distribution: task.DistEqual, Executors: ex, Recurrence: task.RecOnce, DueDate: ptr(s.day(due))}
	if ex[0].Role == task.RoleMain {
		in.Distribution = task.DistMainWithCo
	}
	for _, o := range opts {
		o(&in)
	}
	return must(s.tasks.Send(s.ctx, s.who(by).p, in, nil, "uz")).ID
}

func (s *seeder) execOf(taskID int64, login string) int64 {
	var id int64
	must0(s.pool.QueryRow(s.ctx,
		`select id from task_executor where task_id = $1 and employee_id = $2 and removed_at is null`,
		taskID, s.who(login).id).Scan(&id))
	return id
}

func (s *seeder) result(login string, taskID int64, text string) {
	must0(s.tasks.SubmitResult(s.ctx, s.who(login).p, taskID, task.ResultInput{Text: text, ConfirmClose: true}))
}

func (s *seeder) note(login string, taskID int64, text string, fileIDs ...int64) {
	must0(s.tasks.AddEntry(s.ctx, s.who(login).p, taskID, text, fileIDs))
}

func (s *seeder) resultWith(login string, taskID int64, text string, fileIDs ...int64) {
	must0(s.tasks.SubmitResult(s.ctx, s.who(login).p, taskID, task.ResultInput{Text: text, ConfirmClose: true, FileIDs: fileIDs}))
}

func (s *seeder) release(by string, taskID int64, login string) {
	must0(s.tasks.Release(s.ctx, s.who(by).p, taskID, s.execOf(taskID, login)))
}

func (s *seeder) giveBack(by string, taskID int64, login, comment string) {
	must0(s.tasks.Return(s.ctx, s.who(by).p, taskID, s.execOf(taskID, login), comment))
}

// finish: each executor sends a result and the giver releases them all.
func (s *seeder) finish(by string, taskID int64, logins ...string) {
	for _, l := range logins {
		s.result(l, taskID, "Bajarildi, natija ilova qilindi.")
	}
	for _, l := range logins {
		s.release(by, taskID, l)
	}
}

// next returns the latest instance of the series a task belongs to.
func (s *seeder) next(taskID int64) int64 {
	var id int64
	must0(s.pool.QueryRow(s.ctx,
		`select id from task where series_id = (select series_id from task where id = $1) order by series_seq desc limit 1`, taskID).Scan(&id))
	return id
}

// age moves a whole task `days` back in time: deadline, sending, history, entries,
// executor dates and notifications together, so it reads as if it all happened then.
// History is append-only; its guard is lifted for this one statement only.
func (s *seeder) age(taskID int64, days int) {
	must0(db.InTx(s.ctx, s.pool, func(tx pgx.Tx) error {
		stmts := []string{
			`update task set sent_at = sent_at - make_interval(days => $2), due_date = due_date - $2::int,
			        completed_at = completed_at - make_interval(days => $2),
			        closed_by_main_at = closed_by_main_at - make_interval(days => $2) where id = $1`,
			`update task_executor set assigned_at = assigned_at - make_interval(days => $2),
			        released_at = released_at - make_interval(days => $2),
			        removed_at = removed_at - make_interval(days => $2) where task_id = $1`,
			`update task_entry set created_at = created_at - make_interval(days => $2),
			        withdrawn_at = withdrawn_at - make_interval(days => $2) where task_id = $1`,
			`update notification set created_at = created_at - make_interval(days => $2) where task_id = $1`,
		}
		for _, q := range stmts {
			if _, err := tx.Exec(s.ctx, q, taskID, days); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(s.ctx, `alter table task_history disable trigger task_history_append_only`); err != nil {
			return err
		}
		if _, err := tx.Exec(s.ctx, `update task_history set at = at - make_interval(days => $2) where task_id = $1`, taskID, days); err != nil {
			return err
		}
		_, err := tx.Exec(s.ctx, `alter table task_history enable trigger task_history_append_only`)
		return err
	}))
}

// ---------- the demo installation ----------

func (s *seeder) seed() {
	ctx, admin := s.ctx, s.admin

	// Reference lists (section 4.1 of the requirements).
	rt := s.ref("DOC_TYPE", "RT", names("Rais topshirig'i", "Раис топшириғи", "Поручение председателя"), 1)
	inf := s.ref("DOC_TYPE", "IF", names("Ichki faoliyat", "Ички фаолият", "Внутренняя деятельность"), 2)
	it := s.ref("TASK_TYPE", "IT", names("IT", "IT", "IT"), 1)
	um := s.ref("TASK_TYPE", "UMUMIY", names("Umumiy", "Умумий", "Общее"), 2)
	mr := s.ref("TASK_TYPE", "MASTER", names("Master-reja", "Мастер-режа", "Мастер-план"), 3)
	ax := s.ref("TASK_FORM", "AXBOROT", names("Axborot", "Ахборот", "Информация"), 1)
	tq := s.ref("TASK_FORM", "TAQDIMOT", names("Taqdimot", "Тақдимот", "Презентация"), 2)
	hs := s.ref("TASK_FORM", "HISOBOT", names("Hisobot", "Ҳисобот", "Отчёт"), 3)
	ch := s.ref("TASK_FORM", "CHORA", names("Amaliy chora-tadbir", "Амалий чора-тадбир", "Практические меры"), 4)
	gov := s.ref("ORG_TYPE", "GOV", names("Davlat organi", "Давлат органи", "Государственный орган"), 1)
	s.ref("ORG_TYPE", "MUASSASA", names("Davlat muassasasi", "Давлат муассасаси", "Государственное учреждение"), 2)
	llc := s.ref("ORG_TYPE", "MCHJ", names("Mas'uliyati cheklangan jamiyat", "Масъулияти чекланган жамият", "Общество с ограниченной ответственностью"), 3)
	uRah := s.ref("UNIT_TYPE", "RAHBARIYAT", names("Rahbariyat", "Раҳбарият", "Руководство"), 1)
	uDep := s.ref("UNIT_TYPE", "DEPARTAMENT", names("Departament", "Департамент", "Департамент"), 2)
	uBoshq := s.ref("UNIT_TYPE", "BOSHQARMA", names("Boshqarma", "Бошқарма", "Управление"), 3)
	uBol := s.ref("UNIT_TYPE", "BOLIM", names("Bo'lim", "Бўлим", "Отдел"), 4)
	uKot := s.ref("UNIT_TYPE", "KOTIBIYAT", names("Kotibiyat", "Котибият", "Секретариат"), 5)

	// Custom fields: what a buyer typically adds.
	opt := func(code string, n i18n.Text) customfield.Option {
		return customfield.Option{Code: code, Label: n, Active: true}
	}
	must(s.fields.Create(ctx, admin, customfield.Input{Code: ptr("priority"), Label: names("Muhimlik darajasi", "Муҳимлик даражаси", "Важность"),
		Type: ptr(customfield.TypeSelect), ShowInList: ptr(true), Filterable: ptr(true), SortOrder: ptr(1),
		Options: &[]customfield.Option{
			opt("yuqori", names("Yuqori", "Юқори", "Высокая")),
			opt("orta", names("O'rta", "Ўрта", "Средняя")),
			opt("past", names("Past", "Паст", "Низкая")),
		}}))
	regions := []customfield.Option{
		opt("toshkent_sh", names("Toshkent shahri", "Тошкент шаҳри", "город Ташкент")),
		opt("toshkent_v", names("Toshkent viloyati", "Тошкент вилояти", "Ташкентская область")),
		opt("andijon", names("Andijon viloyati", "Андижон вилояти", "Андижанская область")),
		opt("buxoro", names("Buxoro viloyati", "Бухоро вилояти", "Бухарская область")),
		opt("fargona", names("Farg'ona viloyati", "Фарғона вилояти", "Ферганская область")),
		opt("jizzax", names("Jizzax viloyati", "Жиззах вилояти", "Джизакская область")),
		opt("xorazm", names("Xorazm viloyati", "Хоразм вилояти", "Хорезмская область")),
		opt("namangan", names("Namangan viloyati", "Наманган вилояти", "Наманганская область")),
		opt("navoiy", names("Navoiy viloyati", "Навоий вилояти", "Навоийская область")),
		opt("qashqadaryo", names("Qashqadaryo viloyati", "Қашқадарё вилояти", "Кашкадарьинская область")),
		opt("qoraqalpogiston", names("Qoraqalpog'iston Respublikasi", "Қорақалпоғистон Республикаси", "Республика Каракалпакстан")),
		opt("samarqand", names("Samarqand viloyati", "Самарқанд вилояти", "Самаркандская область")),
		opt("sirdaryo", names("Sirdaryo viloyati", "Сирдарё вилояти", "Сырдарьинская область")),
		opt("surxondaryo", names("Surxondaryo viloyati", "Сурхондарё вилояти", "Сурхандарьинская область")),
	}
	must(s.fields.Create(ctx, admin, customfield.Input{Code: ptr("region"), Label: names("Hudud", "Ҳудуд", "Регион"),
		Type: ptr(customfield.TypeSelect), Filterable: ptr(true), SortOrder: ptr(2), Options: &regions}))

	// Positions (section 2.6).
	pos := func(code string, n i18n.Text, cat string, rank int, role string) int64 {
		return must(s.orgs.CreatePosition(ctx, admin, "uz", org.PositionInput{Code: &code, Name: n, Category: &cat, Rank: &rank, DefaultRole: &role})).ID
	}
	pRais := pos("RAIS", names("Rais", "Раис", "Председатель"), "HEAD", 1, "HEAD")
	pBirinchi := pos("BIRINCHI_ORINBOSAR", names("Raisning birinchi o'rinbosari", "Раиснинг биринчи ўринбосари", "Первый заместитель председателя"), "HEAD", 2, "HEAD")
	pOrinbosar := pos("ORINBOSAR", names("Rais o'rinbosari", "Раис ўринбосари", "Заместитель председателя"), "HEAD", 3, "HEAD")
	pDirektor := pos("DIREKTOR", names("Departament direktori", "Департамент директори", "Директор департамента"), "HEAD", 4, "HEAD")
	pBoshqarma := pos("BOSHQARMA_BOSHLIGI", names("Boshqarma boshlig'i", "Бошқарма бошлиғи", "Начальник управления"), "HEAD", 5, "HEAD")
	pBolim := pos("BOLIM_BOSHLIGI", names("Bo'lim boshlig'i", "Бўлим бошлиғи", "Начальник отдела"), "HEAD", 6, "HEAD")
	pBosh := pos("BOSH_MUTAXASSIS", names("Bosh mutaxassis", "Бош мутахассис", "Главный специалист"), "SPECIALIST", 7, "EXECUTOR")
	pYetakchi := pos("YETAKCHI", names("Yetakchi mutaxassis", "Етакчи мутахассис", "Ведущий специалист"), "SPECIALIST", 8, "EXECUTOR")
	pMutaxassis := pos("MUTAXASSIS", names("Mutaxassis", "Мутахассис", "Специалист"), "SPECIALIST", 9, "EXECUTOR")
	pos("YORDAMCHI", names("Rais yordamchisi", "Раис ёрдамчиси", "Помощник председателя"), "ASSISTANT", 4, "EXECUTOR")

	// The Committee and its structure (three verticals and the Chairman's office).
	qomita := must(s.orgs.CreateOrganization(ctx, admin, "uz", org.OrganizationInput{Code: ptr("QOMITA"),
		Name: names("Urbanizatsiya va uy-joy bozorini barqaror rivojlantirish milliy qo'mitasi",
			"Урбанизация ва уй-жой бозорини барқарор ривожлантириш миллий қўмитаси",
			"Национальный комитет по устойчивому развитию урбанизации и рынка жилья"),
		ShortName: names("Qo'mita", "Қўмита", "Комитет"), TypeID: &gov})).ID
	unitIn := func(orgID, parent int64, n i18n.Text, typ, head int64, staff, order int) int64 {
		in := org.UnitInput{OrganizationID: &orgID, Name: n, TypeID: &typ, SortOrder: &order}
		if parent != 0 {
			in.ParentID = &parent
		}
		if head != 0 {
			in.HeadPositionID = &head
		}
		if staff > 0 {
			in.StaffCount = &staff
		}
		return must(s.orgs.CreateUnit(ctx, admin, "uz", in)).ID
	}
	unit := func(parent int64, n i18n.Text, typ, head int64, staff, order int) int64 {
		return unitIn(qomita, parent, n, typ, head, staff, order)
	}
	rais := unit(0, names("Rais", "Раис", "Председатель"), uRah, pRais, 1, 1)
	depA := unit(rais, names("Raisning birinchi o'rinbosari", "Раиснинг биринчи ўринбосари", "Первый заместитель председателя"), uRah, pBirinchi, 1, 1)
	dUy := unit(depA, names("Uy-joy bozori departamenti", "Уй-жой бозори департаменти", "Департамент рынка жилья"), uDep, pDirektor, 12, 1)
	bFond := unit(dUy, names("Uy-joy fondi boshqarmasi", "Уй-жой фонди бошқармаси", "Управление жилищного фонда"), uBoshq, pBoshqarma, 4, 1)
	bIpo := unit(dUy, names("Ipoteka va moliyalashtirish bo'limi", "Ипотека ва молиялаштириш бўлими", "Отдел ипотеки и финансирования"), uBol, pBolim, 3, 2)
	dUrb := unit(depA, names("Urbanizatsiya siyosati departamenti", "Урбанизация сиёсати департаменти", "Департамент политики урбанизации"), uDep, pDirektor, 12, 2)
	bShahar := unit(dUrb, names("Shaharsozlik boshqarmasi", "Шаҳарсозлик бошқармаси", "Управление градостроительства"), uBoshq, pBoshqarma, 4, 1)
	bHudud := unit(dUrb, names("Hududlarni rivojlantirish bo'limi", "Ҳудудларни ривожлантириш бўлими", "Отдел развития территорий"), uBol, pBolim, 3, 2)
	depB := unit(rais, names("Rais o'rinbosari (raqamlashtirish va monitoring)", "Раис ўринбосари (рақамлаштириш ва мониторинг)", "Заместитель председателя (цифровизация и мониторинг)"), uRah, pOrinbosar, 1, 2)
	bRaqam := unit(depB, names("Raqamlashtirish boshqarmasi", "Рақамлаштириш бошқармаси", "Управление цифровизации"), uBoshq, pBoshqarma, 4, 1)
	bAT := unit(bRaqam, names("Axborot tizimlari bo'limi", "Ахборот тизимлари бўлими", "Отдел информационных систем"), uBol, pBolim, 3, 1)
	bMon := unit(depB, names("Monitoring va tahlil boshqarmasi", "Мониторинг ва таҳлил бошқармаси", "Управление мониторинга и анализа"), uBoshq, pBoshqarma, 4, 2)
	depC := unit(rais, names("Rais o'rinbosari (huquq va xalqaro hamkorlik)", "Раис ўринбосари (ҳуқуқ ва халқаро ҳамкорлик)", "Заместитель председателя (право и международное сотрудничество)"), uRah, pOrinbosar, 1, 3)
	bHuq := unit(depC, names("Huquqiy ta'minot boshqarmasi", "Ҳуқуқий таъминот бошқармаси", "Управление правового обеспечения"), uBoshq, pBoshqarma, 4, 1)
	bXal := unit(depC, names("Xalqaro hamkorlik bo'limi", "Халқаро ҳамкорлик бўлими", "Отдел международного сотрудничества"), uBol, pBolim, 3, 2)
	app := unit(rais, names("Rais apparati", "Раис аппарати", "Аппарат председателя"), uKot, 0, 0, 4)
	bIjro := unit(app, names("Ijro nazorati bo'limi", "Ижро назорати бўлими", "Отдел контроля исполнения"), uBol, pBolim, 1, 1) // two people: shows the over-staff warning
	bKadr := unit(app, names("Kadrlar bo'limi", "Кадрлар бўлими", "Отдел кадров"), uBol, pBolim, 2, 2)

	// Two subordinate organisations, outside the staff, each curated by a vertical (BR-078).
	kadastr := must(s.orgs.CreateOrganization(ctx, admin, "uz", org.OrganizationInput{Code: ptr("KADASTR"),
		Name: names("Kadastr agentligi", "Кадастр агентлиги", "Кадастровое агентство"), TypeID: &gov,
		ParentID: &qomita, CuratorUnitID: &depA, InStaff: ptr(false)})).ID
	kRah := unitIn(kadastr, 0, names("Agentlik rahbariyati", "Агентлик раҳбарияти", "Руководство агентства"), uRah, 0, 0, 1)
	kRey := unitIn(kadastr, kRah, names("Davlat reyestri boshqarmasi", "Давлат реестри бошқармаси", "Управление государственного реестра"), uBoshq, pBoshqarma, 0, 1)
	urbanLab := must(s.orgs.CreateOrganization(ctx, admin, "uz", org.OrganizationInput{Code: ptr("URBANLAB"),
		Name: names("«Urban Lab» MChJ", "«Urban Lab» МЧЖ", "ООО «Urban Lab»"), TypeID: &llc,
		ParentID: &qomita, CuratorUnitID: &depB, InStaff: ptr(false)})).ID
	uLab := unitIn(urbanLab, 0, names("Tahlil markazi", "Таҳлил маркази", "Аналитический центр"), uBol, 0, 0, 1)

	// People.
	head := func(scope int64) org.RoleInput { return org.RoleInput{Role: auth.RoleHead, ScopeUnitID: &scope} }
	exec := org.RoleInput{Role: auth.RoleExecutor}
	giver := org.RoleInput{Role: auth.RoleGiver}
	s.hire("rais", "Rahimov Bahodir", rais, pRais, "2023-02-01", org.RoleInput{Role: auth.RoleHead})
	s.hire("saidov", "Saidov Otabek", depA, pBirinchi, "2023-03-15", head(depA))
	s.hire("hasanov", "Hasanov Jamshid", depB, pOrinbosar, "2024-01-10", head(depB))
	s.hire("ismoilov", "Ismoilov Rustam", depC, pOrinbosar, "2023-09-01", head(depC))
	s.hire("abdullayev", "Abdullayev Sherzod", dUy, pDirektor, "2024-05-20", head(dUy), exec)
	s.hire("holiqov", "Holiqov Anvar", bRaqam, pBoshqarma, "2024-02-12", head(bRaqam), exec)
	s.hire("yusupova", "Yusupova Dilnoza", bIjro, pBosh, "2023-04-03", giver)
	s.hire("xolmatova", "Xolmatova Nigora", bIjro, pYetakchi, "2024-08-01", giver)
	s.hire("karimov", "Karimov Alisher", bFond, pBosh, "2023-06-01", exec)
	s.hire("rahimova", "Rahimova Feruza", bIpo, pBosh, "2023-11-20", exec)
	s.hire("nazarova", "Nazarova Malika", bShahar, pBosh, "2023-07-17", exec)
	s.hire("aliyev", "Aliyev Jasur", bHudud, pYetakchi, "2024-03-04", exec)
	s.hire("tursunov", "Tursunov Sardor", bAT, pBosh, "2023-10-09", exec)
	s.hire("umarov", "Umarov Bekzod", bMon, pBosh, "2023-05-22", exec)
	s.hire("toshmatov", "Toshmatov Ulug'bek", bMon, pMutaxassis, "2025-01-13", exec)
	s.hire("qodirova", "Qodirova Zarina", bHuq, pBosh, "2023-08-14", exec)
	s.hire("ergashev", "Ergashev Doniyor", bXal, pYetakchi, "2024-06-03", exec)
	s.hire("jurayev", "Jo'rayev Akmal", bKadr, pMutaxassis, "2025-02-10", exec)
	s.hire("sobirov", "Sobirov Farrux", kRey, pBosh, "2024-04-01", exec)
	s.hire("mirzayeva", "Mirzayeva Gulnoza", uLab, pYetakchi, "2024-09-16", exec)
	// A task giver limited to the third vertical: sees and manages only what reaches it.
	s.hire("rasulova", "Rasulova Madina", bHuq, pYetakchi, "2024-11-04", org.RoleInput{Role: auth.RoleGiver, ScopeUnitID: &depC})

	// ---------- tasks ----------
	rtUmHs, rtUmAx, rtMrHs, rtMrAx := kind{rt, um, hs}, kind{rt, um, ax}, kind{rt, mr, hs}, kind{rt, mr, ax}
	ifItAx, ifItTq, ifItCh, ifUmAx, ifUmHs := kind{inf, it, ax}, kind{inf, it, tq}, kind{inf, it, ch}, kind{inf, um, ax}, kind{inf, um, hs}
	_ = rtMrAx

	// In progress, deadline in two days; one executor has sent the result, the other works.
	t := s.send("yusupova", rtUmHs, "2026-yil IV chorak yakunlari bo'yicha uy-joy bozori tahlili tayyorlansin va Rais apparatiga kiritilsin.",
		10, s.eq("karimov", "rahimova"), custom("priority", "yuqori", "region", "toshkent_sh"))
	s.resultWith("karimov", t, "Tahlil tayyorlandi, jadvallar ilova qilindi.",
		s.upload("karimov", "Uy-joy bozori IV chorak.xlsx", sheetDoc([][]any{
			{"Hudud", "Sotilgan uylar", "O'rtacha narx (mln so'm)"},
			{"Toshkent shahri", 4120, 812}, {"Samarqand viloyati", 1530, 455}, {"Farg'ona viloyati", 1214, 390},
		})))
	s.age(t, 8)

	// 1-tur in progress: co-executors are adding material for the main executor.
	t = s.send("yusupova", rtUmHs, "Urbanizatsiya darajasi ko'rsatkichlarini hisoblash metodikasi loyihasi ishlab chiqilsin.",
		14, s.mc("nazarova", "aliyev", "umarov"), custom("priority", "orta"))
	s.note("aliyev", t, "Hududlar kesimidagi aholi soni bo'yicha ma'lumotlar ilova qilindi.",
		s.upload("aliyev", "Aholi soni hududlar kesimida.xlsx", sheetDoc([][]any{
			{"Hudud", "Aholi (ming)", "Shahar aholisi (%)"}, {"Toshkent shahri", 3040, 100}, {"Andijon viloyati", 3320, 52},
		})))
	s.note("umarov", t, "Statistika agentligining so'nggi ma'lumotlari yuborildi.")
	s.note("nazarova", t, "Loyihaning birinchi tahriri tayyor, hamijrochilar izohlari kiritilmoqda.")
	s.age(t, 5)

	// Due today.
	t = s.send("yusupova", ifItAx, "Elektron hujjat aylanishi tizimi bo'yicha foydalanuvchilar uchun qo'llanma ishlab chiqilsin.", 6, s.eq("tursunov"))
	s.age(t, 6)

	// Overdue: one result returned for rework, the other executor has not answered.
	t = s.send("yusupova", rtUmAx, "Ko'p qavatli uylar qurilishi rejasi ijrosi bo'yicha hududlar kesimida ma'lumot tayyorlansin.",
		5, s.eq("umarov", "aliyev"), custom("priority", "yuqori"))
	s.result("umarov", t, "Ma'lumot tayyorlandi.")
	s.giveBack("yusupova", t, "umarov", "Samarqand va Buxoro viloyatlari bo'yicha ma'lumot yetishmaydi.")
	s.age(t, 12)

	// Overdue, nobody has answered.
	t = s.send("yusupova", rtUmHs, "Uy-joy kooperativlari faoliyatini tartibga soluvchi normativ-huquqiy hujjatlar tahlil qilinsin.",
		10, s.eq("qodirova"), custom("priority", "orta"))
	s.age(t, 15)

	// Far deadline, sent by the second task giver.
	t = s.send("xolmatova", ifUmAx, "Xalqaro moliya institutlari bilan hamkorlikdagi loyihalar ro'yxati yangilansin.", 20, s.eq("ergashev"))
	s.age(t, 2)

	// Completed on time.
	t = s.send("yusupova", rtUmHs, "Ipoteka kreditlari bo'yicha oylik monitoring natijalari umumlashtirilsin.", 10, s.eq("rahimova"))
	s.finish("yusupova", t, "rahimova")
	s.age(t, 12)

	// Completed late: released a week after the deadline.
	t = s.send("yusupova", rtMrHs, "Davlat dasturi doirasida qurilgan uylarning foydalanishga topshirilishi holati o'rganilsin.",
		3, s.eq("karimov"), custom("priority", "yuqori"))
	s.age(t, 10)
	s.finish("yusupova", t, "karimov")

	// 1-tur closed by the main executor, waiting for the giver.
	t = s.send("yusupova", rtUmHs, "Shaharsozlik me'yorlariga o'zgartirishlar kiritish bo'yicha takliflar tayyorlansin.", 12, s.mc("aliyev", "nazarova"))
	s.note("nazarova", t, "Amaldagi me'yorlar bilan qiyosiy jadval ilova qilindi.")
	s.result("aliyev", t, "Takliflar loyihasi tayyorlandi, hamijrochi izohlari inobatga olindi.")
	s.age(t, 4)

	// A subordinate organisation's employee, seen in the first deputy's vertical.
	t = s.send("yusupova", rtUmAx, "Ko'chmas mulk ob'ektlari bo'yicha ma'lumotlar davlat kadastri bilan solishtirilsin.",
		15, s.eq("sobirov"), custom("region", "toshkent_v"))
	s.age(t, 3)

	// The other subordinate organisation, in the second deputy's vertical.
	t = s.send("xolmatova", ifItTq, "Shahar muhiti sifati indeksini hisoblash uchun ochiq ma'lumotlar to'plami shakllantirilsin.", 7, s.eq("mirzayeva"))
	s.age(t, 1)

	// Permanent: no deadline, notes added over time.
	t = s.send("yusupova", ifItCh, "Axborot xavfsizligi talablariga rioya etilishi doimiy nazoratga olinsin.", 0,
		s.eq("tursunov", "umarov"), recurring(task.RecPermanent, 0))
	s.note("tursunov", t, "Choraklik tekshiruv o'tkazildi, aniqlangan kamchiliklar bartaraf etildi.")
	s.age(t, 40)

	// Weekly: three past instances completed, the fourth due today.
	first := s.send("yusupova", ifUmAx, "Haftalik ishchi guruh yig'ilishi bayonnomasi tayyorlansin va ishtirokchilarga yuborilsin.",
		0, s.eq("karimov"), recurring(task.RecWeekly, 0))
	instances := []int64{first}
	for range 3 {
		s.finish("yusupova", instances[len(instances)-1], "karimov")
		instances = append(instances, s.next(first))
	}
	for _, id := range instances {
		s.age(id, 21)
	}

	// Monthly, first instance in progress.
	s.send("yusupova", rtUmHs, "Hududlarda uy-joy fondi holati bo'yicha oylik hisobot tayyorlansin.", 20, s.eq("nazarova"), recurring(task.RecMonthly, 0))

	// Every 3 days: the executor asks to take the series off control for good; the giver must decide.
	first = s.send("yusupova", ifUmAx, "Qurilish materiallari narxlari monitoringi ma'lumotlari yangilansin.", 0, s.eq("umarov"), recurring(task.RecEveryN, 3))
	s.finish("yusupova", first, "umarov")
	second := s.next(first)
	must0(s.tasks.SubmitResult(ctx, s.who("umarov").p, second, task.ResultInput{
		Text: "Monitoring yakunlandi: narxlar endi avtomatik ravishda yangilanadi.", StopSeries: true, ConfirmStop: true}))
	s.age(first, 3)
	s.age(second, 3)

	// Its executor leaves the organisation: flagged for reassignment, the giver is told.
	t = s.send("yusupova", ifUmAx, "Xodimlar malakasini oshirish rejasi bo'yicha ma'lumot tayyorlansin.", 10, s.eq("toshmatov"))
	s.age(t, 3)

	// Completed, then reopened by the giver.
	t = s.send("yusupova", rtUmHs, "Ijro intizomi holati bo'yicha choraklik tahliliy ma'lumot tayyorlansin.", 10, s.eq("aliyev"))
	s.finish("yusupova", t, "aliyev")
	must0(s.tasks.Reopen(ctx, s.who("yusupova").p, t, "Natijada hududlar kesimidagi raqamlar keltirilmagan."))
	s.age(t, 6)

	// The second giver's tasks.
	t = s.send("xolmatova", ifItTq, "Xalqaro tajriba asosida «Aqlli shahar» konsepsiyasi bo'yicha taqdimot tayyorlansin.", 25, s.eq("ergashev", "tursunov"))
	s.result("tursunov", t, "Taqdimotning texnik qismi tayyorlandi.")
	s.age(t, 4)
	t = s.send("xolmatova", ifUmHs, "Fuqarolarning murojaatlari bo'yicha choraklik umumlashtirilgan ma'lumot tayyorlansin.", 2, s.eq("qodirova"))
	s.age(t, 1)

	// Three executors across both verticals.
	t = s.send("yusupova", rtMrHs, "Yangi turar-joy majmualarining ijtimoiy infratuzilma ob'ektlari bilan ta'minlanganligi o'rganilsin.",
		18, s.eq("aliyev", "karimov", "nazarova"), custom("priority", "orta", "region", "samarqand"))
	s.result("nazarova", t, "Samarqand shahridagi 12 ta majmua o'rganildi, natijalar jadvalda.")
	s.age(t, 3)

	// Overdue with the result sent late, waiting for review.
	t = s.send("yusupova", rtMrAx, "Bosh rejalar loyihalarini ishlab chiqish jadvali ijrosi ko'rib chiqilsin.", 8, s.eq("nazarova"), custom("priority", "yuqori"))
	s.age(t, 20)
	s.result("nazarova", t, "Jadval ijrosi ko'rib chiqildi, 3 ta shahar bo'yicha kechikish sabablari ko'rsatildi.")

	// Near deadline.
	t = s.send("yusupova", ifUmAx, "Ipoteka bozori ishtirokchilari bilan uchrashuv uchun ma'lumotnoma tayyorlansin.", 3, s.eq("rahimova"))
	s.age(t, 1)

	// Completed long ago.
	t = s.send("yusupova", rtUmHs, "Ko'chmas mulk bozori bo'yicha yillik tahliliy hisobot tayyorlansin.", 15, s.eq("karimov", "rahimova"))
	s.finish("yusupova", t, "karimov", "rahimova")
	s.age(t, 30)
	t = s.send("yusupova", ifItCh, "Qo'mita veb-saytidagi ochiq ma'lumotlar yangilansin.", 5, s.eq("tursunov"))
	s.finish("yusupova", t, "tursunov")
	s.age(t, 9)

	// The second giver's task completed late.
	t = s.send("xolmatova", ifUmAx, "Xalqaro tashkilotlar bilan imzolangan memorandumlar ijrosi to'g'risida ma'lumot berilsin.", 2, s.eq("ergashev"))
	s.age(t, 6)
	s.finish("xolmatova", t, "ergashev")

	// Overdue in the subordinate organisation.
	t = s.send("yusupova", rtUmHs, "Yer uchastkalarini ajratish bo'yicha kadastr hujjatlari rasmiylashtirilishi muddatlari tahlil qilinsin.",
		4, s.eq("sobirov"), custom("region", "toshkent_v"))
	s.age(t, 9)

	// Based on a meeting protocol.
	t = s.send("yusupova", rtUmHs, "Rais yig'ilishi bayonnomasining 3-bandi ijrosi ta'minlansin: hududiy boshqarmalar faoliyati samaradorligi baholansin.",
		12, s.eq("umarov", "qodirova"), basis("12-B", s.day(-3)),
		withFiles(s.upload("yusupova", "Rais yig'ilishi bayonnomasi 12-B.pdf", pdfDoc(
			"Rais yig'ilishi bayonnomasi No 12-B",
			"3. Hududiy boshqarmalar faoliyati samaradorligi baholansin.",
			"Ijrochilar: Monitoring va tahlil boshqarmasi, Huquqiy ta'minot boshqarmasi.",
			"Muddat: 12 kun."))))
	s.age(t, 2)

	// Due today, in Urban Lab.
	t = s.send("xolmatova", ifUmAx, "Matbuot xizmati uchun haftalik yangiliklar dayjesti tayyorlansin.", 1, s.eq("mirzayeva"))
	s.age(t, 1)

	// A department director who is also an executor.
	t = s.send("yusupova", rtUmAx, "Uy-joy bozori departamentining 2027-yilgi ish rejasi loyihasi taqdim etilsin.", 9, s.eq("abdullayev"))
	s.age(t, 2)

	// The giver limited to the third vertical: her own tasks, to people in that vertical.
	t = s.send("rasulova", rtUmAx, "Xalqaro shartnomalar loyihalarining huquqiy ekspertizasi o'tkazilsin.", 6, s.eq("qodirova", "ergashev"))
	s.result("ergashev", t, "Ikki shartnoma loyihasi bo'yicha xulosa tayyorlandi.")
	s.age(t, 2)

	// Daily: yesterday's instance done, today's in progress.
	first = s.send("xolmatova", ifItAx, "Axborot tizimlari ishlashi bo'yicha kunlik holat ma'lumoti yuborilsin.", 0,
		s.eq("tursunov"), recurring(task.RecDaily, 0))
	s.finish("xolmatova", first, "tursunov")
	s.age(first, 1)
	s.age(s.next(first), 1)

	// Monthly on the 31st: in a 30-day month the deadline is the month's last day (BR-047).
	s.send("xolmatova", rtUmHs, "Ijro intizomi bo'yicha oylik hisobot har oyning oxirgi kunida taqdim etilsin.", 0,
		s.eq("rahimova"), monthly(31))

	// 1-tur whose main executor is about to leave: the giver will have to name a new one.
	t = s.send("yusupova", rtUmAx, "Xodimlarning attestatsiyadan o'tishi jadvali tayyorlansin.", 9, s.mc("toshmatov", "jurayev"))
	s.note("jurayev", t, "Kadrlar bo'limidagi ro'yxat ilova qilindi.",
		s.upload("jurayev", "Attestatsiya ro'yxati.pdf", pdfDoc("Attestatsiya ro'yxati", "1. Xodimlar ro'yxati kadrlar bo'limida.")))
	s.age(t, 2)

	// The dismissal comes last, so the flag and the notice land on an open task.
	must(s.orgs.Dismiss(ctx, admin, s.who("toshmatov").id))

	// Two drafts: not tasks yet, visible only to their author.
	for _, payload := range []map[string]any{
		{"docTypeId": rt, "taskTypeId": um, "formId": hs, "text": "Hududiy boshqarmalar faoliyatini baholash mezonlari ishlab chiqilsin.", "distribution": "EQUAL", "recurrence": "ONCE"},
		{"docTypeId": inf, "text": "Yangi xodimlar uchun tizimdan foydalanish bo'yicha o'quv mashg'uloti tashkil etilsin."},
	} {
		raw, _ := json.Marshal(payload)
		must(s.tasks.CreateDraft(ctx, s.who("yusupova").p, raw))
	}
}

func (s *seeder) report() {
	var total, inProgress, overdue, done, late int
	must0(s.pool.QueryRow(s.ctx, `
		select count(*), count(*) filter (where status = 'IN_PROGRESS'), count(*) filter (where status = 'OVERDUE'),
		       count(*) filter (where status = 'DONE'), count(*) filter (where completed_late)
		  from task_v`).Scan(&total, &inProgress, &overdue, &done, &late))
	fmt.Printf("Demo data created: %d tasks — %d in progress, %d overdue, %d done (%d late).\n", total, inProgress, overdue, done, late)
	fmt.Println("People (all with DEMO_PASSWORD; the administrator keeps EDO_ADMIN_PASSWORD):")
	for _, login := range []string{"yusupova", "xolmatova", "rais", "saidov", "hasanov", "ismoilov", "abdullayev", "holiqov",
		"karimov", "rahimova", "nazarova", "aliyev", "tursunov", "umarov", "qodirova", "ergashev", "jurayev", "sobirov", "mirzayeva", "toshmatov", "rasulova"} {
		p := s.who(login)
		roles := ""
		for i, r := range p.p.Roles {
			if i > 0 {
				roles += ", "
			}
			roles += r.Role
			if r.ScopeUnitID != nil {
				roles += " (scope)"
			}
		}
		if login == "toshmatov" {
			roles += " (dismissed)"
		}
		fmt.Printf("  %-11s %-20s %s\n", login, p.p.FullName, roles)
	}
}
