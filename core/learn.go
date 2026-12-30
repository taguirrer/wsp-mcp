package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"go.mau.fi/whatsmeow/types"
)

// Las fichas se rellenan solas, de tres fuentes que no se mezclan:
//   - el historial, con cuentas exactas: quién es cada número, a cuál se escribe desde cada
//     cuenta y cómo le escribe el usuario;
//   - un modelo de lenguaje local, que solo elige una relación de una lista y propone temas que
//     tienen que estar en los mensajes: nadie puede colar texto propio en una ficha;
//   - El asistente, con save_contact.
// Lo que el usuario haya puesto a mano no lo cambia ninguna.

const (
	byUser = "user"
	byAI   = "claude" // así está en las fichas ya guardadas, sea cual sea el asistente

	minSent      = 3  // mensajes del usuario para que alguien merezca ficha
	minSentMerge = 10 // y para fiarse de un nombre que se ha puesto la otra persona
	minTexts     = 8  // textos para que el modelo local tenga algo que mirar
	newTexts     = 40 // textos nuevos para volver a mirar
	windowSize   = 40
)

func (h *Hub) auto() bool { return h.people.Setting("auto", "on") == "on" }

// MARK: del historial

// Talk resume la conversación con un número en una cuenta.
type Talk struct {
	JID, Name, Push            string
	Sent, Sent90, Sent365, Got int
}

func (s *Store) Talks(now time.Time) ([]Talk, error) {
	rows, err := s.db.Query(`SELECT m.chat,COALESCE(MAX(ct.name),''),COALESCE(MAX(ct.push),''),SUM(m.from_me),SUM(m.from_me AND m.ts>?),SUM(m.from_me AND m.ts>?),SUM(1-m.from_me)
	  FROM messages m LEFT JOIN contacts ct ON ct.jid=m.chat WHERE m.chat LIKE '%@s.whatsapp.net' GROUP BY m.chat ORDER BY 4 DESC,1`,
		now.AddDate(0, 0, -90).Unix(), now.AddDate(-1, 0, 0).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Talk
	for rows.Next() {
		var t Talk
		if err = rows.Scan(&t.JID, &t.Name, &t.Push, &t.Sent, &t.Sent90, &t.Sent365, &t.Got); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func words(s string) int { return len(strings.Fields(s)) }

// same dice si dos números son de la misma persona. El nombre de la agenda lo ha puesto el usuario;
// el público lo elige cualquiera, así que tiene que ser completo y de alguien con quien ya se habla.
func same(a, b Talk) bool {
	if a.Name != "" && b.Name != "" {
		return fold(a.Name) == fold(b.Name) && words(a.Name) >= 2
	}
	if a.Sent < minSentMerge || b.Sent < minSentMerge {
		return false
	}
	for _, x := range []string{a.Name, a.Push} {
		if words(x) >= 3 && (fold(x) == fold(b.Name) || fold(x) == fold(b.Push)) {
			return true
		}
	}
	return false
}

// usual es el número al que más se escribe desde una cuenta, si está claro.
func usual(ts []Talk) string {
	for _, count := range []func(Talk) int{func(t Talk) int { return t.Sent90 }, func(t Talk) int { return t.Sent365 }, func(t Talk) int { return t.Sent }} {
		sum, best := 0, Talk{}
		for _, t := range ts {
			if sum += count(t); count(t) > count(best) {
				best = t
			}
		}
		if sum >= minSent {
			if count(best)*10 >= sum*7 {
				return best.JID
			}
			return ""
		}
	}
	return ""
}

// fill crea y pone al día las fichas con lo que dice el historial.
func (h *Hub) fill(now time.Time) (changed bool, err error) {
	h.peopleMu.Lock()
	defer h.peopleMu.Unlock()
	all, err := h.people.All()
	if err != nil {
		return false, err
	}
	skip, err := h.people.Ignored()
	if err != nil {
		return false, err
	}
	total, perAccount := map[string]Talk{}, map[string]map[string]Talk{}
	var order []string
	for _, a := range h.linked() {
		ts, err := a.store.Talks(now)
		if err != nil {
			return false, err
		}
		perAccount[a.id] = map[string]Talk{}
		for _, t := range ts {
			perAccount[a.id][t.JID] = t
			x, ok := total[t.JID]
			if !ok {
				order = append(order, t.JID)
			}
			total[t.JID] = Talk{t.JID, cmp.Or(x.Name, oneLine(t.Name)), cmp.Or(x.Push, oneLine(t.Push)), x.Sent + t.Sent, x.Sent90 + t.Sent90, x.Sent365 + t.Sent365, x.Got + t.Got}
		}
	}
	for _, a := range h.linked() { // el chat con uno mismo no es una persona
		skip[a.wa.Me()] = true
	}
	before := map[string]Person{}
	for _, p := range all {
		before[p.ID] = p
	}
	all = slices.Clone(all)
	for i := range all {
		all[i].Numbers, all[i].Routes = slices.Clone(all[i].Numbers), maps.Clone(all[i].Routes)
	}
	for _, jid := range order {
		t := total[jid]
		if t.Sent < minSent || t.Got == 0 || skip[jid] || cmp.Or(t.Name, t.Push) == "" || slices.ContainsFunc(all, func(p Person) bool { return p.has(jid) }) {
			continue
		}
		i := slices.IndexFunc(all, func(p Person) bool {
			return p.By["numbers"] != byUser && p.Send != "free" && slices.ContainsFunc(p.Numbers, func(n Number) bool { return same(total[n.JID], t) })
		})
		if i < 0 {
			i, all = len(all), append(all, Person{ID: newID()[:12], By: map[string]string{}, Routes: map[string]string{}, Links: []Link{}})
		}
		all[i].Numbers = append(all[i].Numbers, Number{JID: jid})
	}
	for i := range all {
		p := &all[i]
		var name, push string
		var others []string
		for _, n := range p.Numbers {
			t := total[n.JID]
			name, push = cmp.Or(name, t.Name), cmp.Or(push, t.Push)
			others = append(others, t.Name, t.Push)
		}
		if n := clip(cmp.Or(name, push), 60); p.By["name"] == "" && n != "" && (p.Name == "" || name != "") {
			p.Name = n
		}
		if p.By["aliases"] == "" {
			var as []string
			for _, o := range others {
				o = strings.ReplaceAll(o, ",", " ")
				if o != "" && fold(o) != fold(p.Name) && !slices.ContainsFunc(as, func(x string) bool { return fold(x) == fold(o) }) {
					as = append(as, o)
				}
			}
			if len(as) > 0 {
				p.Aliases = clip(strings.Join(as[:min(len(as), 4)], ", "), 200)
			}
		}
		for id, ts := range perAccount {
			if len(p.Numbers) < 2 || p.By["route:"+id] != "" {
				continue
			}
			var mine []Talk
			for _, n := range p.Numbers {
				mine = append(mine, ts[n.JID])
			}
			if r := usual(mine); r != "" {
				p.Routes[id] = r
			} else {
				delete(p.Routes, id)
			}
		}
		if old, ok := before[p.ID]; ok && reflect.DeepEqual(old, *p) {
			continue
		}
		if err := h.people.Save(*p); err != nil {
			return changed, err
		}
		changed = true
	}
	return changed, nil
}

// MARK: cómo le escribe el usuario

var (
	reTu    = regexp.MustCompile(`\b(tu|te|ti|contigo|tienes|puedes|quieres|sabes|estas|eres|vas|dime|avisame)\b`)
	reUsted = regexp.MustCompile(`\b(usted|ustedes)\b`)
	reLang  = map[string]*regexp.Regexp{
		"español": regexp.MustCompile(`\b(que|el|los|las|con|para|pero|una|muy|hoy|manana|gracias|esta|por|y|lo)\b`),
		"catalán": regexp.MustCompile(`\b(amb|aixo|pero|els|molt|avui|dema|gracies|aquest|per|i|ho|una|que|teu|soc|som|fem|vaig)\b`),
		"inglés":  regexp.MustCompile(`\b(the|and|you|is|to|for|with|thanks|we|it|are|have)\b`),
	}
)

// style describe cómo escribe el usuario a alguien, a partir de sus propios mensajes.
func style(mine []string) string {
	if len(mine) < 5 {
		return ""
	}
	tu, usted, emoji := 0, 0, 0
	lang, sizes := map[string]int{}, []int{}
	for _, s := range mine {
		f := fold(s)
		tu += len(reTu.FindAllString(f, -1))
		usted += len(reUsted.FindAllString(f, -1))
		for l, re := range reLang {
			lang[l] += len(re.FindAllString(f, -1))
		}
		if strings.ContainsFunc(s, func(r rune) bool { return r >= 0x1F300 || (r >= 0x2600 && r < 0x27C0) }) {
			emoji++
		}
		sizes = append(sizes, len([]rune(s)))
	}
	var out []string
	best, n, second := "", 0, 0
	for _, l := range slices.Sorted(maps.Keys(lang)) {
		if lang[l] > n {
			best, n, second = l, lang[l], n
		} else {
			second = max(second, lang[l])
		}
	}
	if n >= 5 && n*2 >= second*3 {
		out = append(out, "en "+best)
	}
	if usted > 0 && usted*3 >= tu {
		out = append(out, "de usted")
	} else if tu >= 3 {
		out = append(out, "de tú")
	}
	slices.Sort(sizes)
	switch m := sizes[len(sizes)/2]; {
	case m < 30:
		out = append(out, "mensajes muy cortos")
	case m < 90:
		out = append(out, "mensajes cortos")
	default:
		out = append(out, "mensajes largos")
	}
	if emoji*5 >= len(mine) {
		out = append(out, "con emojis")
	}
	return strings.Join(out, ", ")
}

// Mine son los últimos textos del usuario en un chat permitido.
func (s *Store) Mine(jid string, limit int) (out []string) {
	if _, ok := s.GetChat(jid); !ok {
		return nil
	}
	rows, err := s.db.Query(`SELECT text FROM messages WHERE chat=? AND from_me=1 AND kind='text' AND deleted=0 AND text<>'' ORDER BY ts DESC LIMIT ?`, jid, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	for rows.Next() {
		var t string
		if rows.Scan(&t) == nil {
			out = append(out, t)
		}
	}
	return
}

// MARK: del modelo local

// Insight es lo que ha deducido el modelo de un chat. Se guarda por chat y no por persona para
// no enseñar a la IA nada que venga de un chat al que no tiene acceso.
type Insight struct {
	Kind   string
	Topics []string
	Texts  int // cuántos textos había al mirarlo
}

// chatter son palabras que salen en cualquier chat y no dicen de qué se habla.
var chatter = strings.Fields("hola buenas buenos dias tardes noches que tal bien mal vale gracias perfecto genial claro nada todo hoy manana ayer luego ahora algo asi me encanta verdad lunes martes miercoles jueves viernes sabado domingo")

// particles no cambian de qué se habla: «en bici» es «bici».
var particles = strings.Fields("el la los las un una de del en no con a al por para mi tu su the of")

// business son comienzos habituales de contactos que no son personas.
var business = strings.Fields("taller hotel bar restaurante cafeteria clinica farmacia tienda hospital dentista escuela colegio gimnasio peluqueria floristeria inmobiliaria gestoria banco seguros fontanero electricista medico doctor doctora casa oficina grupo")

var laughter = regexp.MustCompile(`^(j+[aeiou]+|h+a+){2,}[jh]*$`)

func letters(s string) []string {
	return strings.FieldsFunc(fold(s), func(r rune) bool { return !unicode.IsLetter(r) && r != '·' })
}

// topicKey es igual en los temas que dicen lo mismo: sin acentos, plurales ni partículas.
func topicKey(t string) string {
	var out []string
	for _, w := range letters(t) {
		if !slices.Contains(particles, w) {
			if len(w) > 3 {
				w = strings.TrimSuffix(w, "s")
			}
			out = append(out, w)
		}
	}
	return strings.Join(out, " ")
}

// tidy quita de los temas los repetidos, las risas y los nombres de personas.
func tidy(topics []string, names map[string]bool) (out []string) {
	at := map[string]int{}
	for _, t := range topics {
		ws, k := letters(t), topicKey(t)
		if k == "" || !slices.ContainsFunc(ws, func(w string) bool {
			return !slices.Contains(chatter, w) && !slices.Contains(particles, w) && !laughter.MatchString(w) && !isName(w, names)
		}) {
			continue
		}
		i, dup := at[k]
		if !dup {
			at[k], out = len(out), append(out, t)
			continue
		}
		// De dos iguales queda el más corto y, si no, el que lleva los acentos.
		if n, m := len(ws), len(letters(out[i])); n < m || n == m && fold(t) == fold(out[i]) && len(t) > len(out[i]) {
			out[i] = t
		}
	}
	return
}

// isName reconoce un nombre de pila de la agenda, también abreviado: «fede» por Federico.
func isName(w string, names map[string]bool) bool {
	if names[w] {
		return true
	}
	if len(w) < 4 {
		return false
	}
	for n := range names {
		if strings.HasPrefix(n, w) {
			return true
		}
	}
	return false
}

// firstNames son los nombres de pila que el usuario tiene en su agenda. Los que también dan nombre
// a un grupo o a un negocio no cuentan: «Taller Ruiz» no hace de «taller» una persona.
func (h *Hub) firstNames() map[string]bool {
	out := map[string]bool{}
	for _, a := range h.linked() {
		cs, _ := a.store.AllContacts()
		for _, c := range cs {
			if ws := letters(c.Name); len(ws) > 0 && len(ws[0]) > 2 {
				out[ws[0]] = true
			}
		}
	}
	for _, a := range h.linked() {
		for _, g := range a.store.groupNames() {
			for _, w := range letters(g) {
				delete(out, w)
			}
		}
	}
	for _, w := range business {
		delete(out, w)
	}
	return out
}

func (s *Store) groupNames() (out []string) {
	rows, err := s.db.Query(`SELECT name FROM chats WHERE is_group=1 AND name<>''`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			out = append(out, n)
		}
	}
	return
}

// clues es lo que hace falta para resumir lo deducido de cualquier persona.
type clues struct {
	seen         map[string]Insight
	mates, names map[string]bool
}

func (h *Hub) clues() clues {
	seen, _ := h.people.Insights()
	return clues{seen, h.workmates(seen), h.firstNames()}
}

const kindWork = "trabajo"

var relations = []string{"pareja", "familia", "amistad", kindWork, "comercio"}

func (s *People) Insights() (map[string]Insight, error) {
	rows, err := s.db.Query(`SELECT account||' '||jid,kind,topics,texts FROM insights`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Insight{}
	for rows.Next() {
		var k, topics string
		var i Insight
		if err = rows.Scan(&k, &i.Kind, &topics, &i.Texts); err != nil {
			return nil, err
		}
		if topics != "" {
			i.Topics = strings.Split(topics, ", ")
		}
		out[k] = i
	}
	return out, rows.Err()
}

func (s *People) PutInsight(account, jid string, i Insight) error {
	_, err := s.db.Exec(`INSERT OR REPLACE INTO insights VALUES(?,?,?,?,?)`, account, jid, i.Kind, strings.Join(i.Topics, ", "), i.Texts)
	return err
}

// TextCount cuenta los textos de un chat; cero si el usuario no da acceso a él.
func (s *Store) TextCount(jid string) (n int) {
	if _, ok := s.GetChat(jid); !ok {
		return 0
	}
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM messages WHERE chat=? AND kind='text' AND deleted=0 AND text<>''`, jid).Scan(&n)
	return
}

// windows son los últimos textos de un chat en trozos que caben en el modelo, del más reciente al
// más antiguo, y los textos sueltos.
func (s *Store) windows(jid, name string) (chunks, texts []string, err error) {
	ms, err := s.Messages(jid, 0, 0, windowSize*4)
	if err != nil {
		return nil, nil, err
	}
	var lines []string
	for _, m := range ms {
		if m.Kind != "text" || m.Deleted || m.Text == "" {
			continue
		}
		who := name
		if strings.HasSuffix(jid, "@"+types.GroupServer) {
			who = clip(oneLine(m.SenderName), 40)
		}
		if m.FromMe {
			who = "Yo"
		}
		t := clip(oneLine(m.Text), 200)
		lines, texts = append(lines, who+": "+t), append(texts, t)
	}
	for end := len(lines); end >= minTexts && len(chunks) < 3; end -= windowSize {
		chunks = append(chunks, strings.Join(lines[max(0, end-windowSize):end], "\n"))
	}
	return
}

// digest comprueba lo que ha dicho el modelo: la relación, por mayoría y de la lista; los temas,
// solo palabras que salgan en dos mensajes distintos.
func digest(kinds, topics, texts []string) (i Insight) {
	votes := map[string]int{}
	for _, k := range kinds {
		votes[k]++
	}
	for _, r := range relations {
		if votes[r]*2 > len(kinds) {
			i.Kind = r
		}
	}
	in := make([][]string, len(texts))
	for n, t := range texts {
		in[n] = letters(t)
	}
	for _, t := range topics {
		t = strings.ToLower(oneLine(t))
		ws := letters(t)
		if !slices.ContainsFunc(ws, func(w string) bool { return !slices.Contains(chatter, w) }) || len(ws) > 3 || len([]rune(t)) < 4 || len([]rune(t)) > 30 || strings.ContainsFunc(t, func(r rune) bool { return !unicode.IsLetter(r) && r != ' ' && r != '·' }) || slices.Contains(i.Topics, t) {
			continue
		}
		n := 0
		for _, m := range in {
			if !slices.ContainsFunc(ws, func(w string) bool { return !slices.Contains(m, w) }) {
				n++
			}
		}
		if n >= 2 {
			i.Topics = append(i.Topics, t)
		}
	}
	i.Topics = tidy(i.Topics, nil)
	i.Topics = i.Topics[:min(len(i.Topics), 8)]
	return
}

// errBusy: no hay modelo, o macOS no lo deja correr ahora (falta memoria, ahorro de energía...).
var errBusy = errors.New("el modelo local no está disponible ahora")

// sharedGroups son los grupos permitidos en los que escribe el usuario, con quien ha escrito en ellos
// más de una vez.
func (s *Store) sharedGroups() (map[string]Group, error) {
	rows, err := s.db.Query(`SELECT m.chat,COALESCE(c.name,''),m.sender FROM messages m JOIN chats c ON c.jid=m.chat WHERE c.is_group=1 AND ` + permitted + `AND m.from_me=0
	  AND m.chat IN (SELECT chat FROM messages GROUP BY chat HAVING SUM(from_me)>=` + fmt.Sprint(minSent) + `) GROUP BY m.chat,m.sender HAVING COUNT(*)>1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Group{}
	for rows.Next() {
		var jid, name, sender string
		if err = rows.Scan(&jid, &name, &sender); err != nil {
			return nil, err
		}
		g := out[jid]
		g.Name, g.Senders = name, append(g.Senders, sender)
		out[jid] = g
	}
	return out, rows.Err()
}

// workmates son los números que escriben con el usuario en algún grupo de trabajo.
func (h *Hub) workmates(seen map[string]Insight) map[string]bool {
	out := map[string]bool{}
	for _, a := range h.linked() {
		gs, err := a.store.sharedGroups()
		if err != nil {
			continue
		}
		for jid, g := range gs {
			if seen[a.id+" "+jid].Kind == kindWork {
				for _, s := range g.Senders {
					out[s] = true
				}
			}
		}
	}
	return out
}

// study pasa por el modelo local los chats con novedades: los de cada persona con ficha y los grupos
// que comparten con el usuario. Para si la app dice que ahora no.
func (h *Hub) study(ctx context.Context, pause time.Duration) (changed bool, err error) {
	seen, err := h.people.Insights()
	if err != nil {
		return false, err
	}
	all, err := h.people.All()
	if err != nil {
		return false, err
	}
	type job struct {
		a         *Account
		jid, name string
		group     bool
	}
	var jobs []job
	for _, a := range h.linked() {
		gs, err := a.store.sharedGroups()
		if err != nil {
			return false, err
		}
		for _, jid := range slices.Sorted(maps.Keys(gs)) {
			if g := gs[jid]; slices.ContainsFunc(all, func(p Person) bool { return slices.ContainsFunc(g.Senders, p.has) }) {
				jobs = append(jobs, job{a, jid, "grupo «" + clip(oneLine(g.Name), 60) + "»", true})
			}
		}
		for _, p := range all {
			for _, n := range p.Numbers {
				jobs = append(jobs, job{a, n.JID, p.Name, false})
			}
		}
	}
	slices.SortStableFunc(jobs, func(x, y job) int { // los grupos, que son pocos y dicen algo de muchos, primero
		return cmp.Compare(btoi(y.group), btoi(x.group))
	})
	for _, j := range jobs {
		key := j.a.id + " " + j.jid
		texts := j.a.store.TextCount(j.jid)
		old, done := seen[key]
		if texts < minTexts || done && texts-old.Texts < newTexts {
			continue
		}
		if !h.auto() || ctx.Err() != nil || h.byID(j.a.id) == nil {
			return changed, nil
		}
		chunks, words, err := j.a.store.windows(j.jid, j.name)
		if err != nil {
			return changed, err
		}
		var r reply
		if len(chunks) > 0 {
			if r, err = h.ask(ctx, newID(), map[string]any{"ev": "study", "name": j.name, "chunks": chunks}, 2*time.Minute); err != nil || !r.OK {
				return changed, errBusy
			}
		}
		var i Insight
		if !j.group {
			i = digest(r.Kinds, r.Topics, words)
		} else if slices.Contains(r.Kinds, kindWork) { // en un grupo de trabajo también se bromea: basta un trozo
			i.Kind = kindWork
		}
		i.Texts = texts
		if err = h.people.PutInsight(j.a.id, j.jid, i); err != nil {
			return changed, err
		}
		changed = true
		if len(seen)%10 == 9 { // que se vea avanzar
			h.sendPeople()
		}
		seen[key] = i
		select {
		case <-time.After(pause):
		case <-ctx.Done():
			return changed, nil
		}
	}
	return changed, nil
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// learn mantiene las fichas al día mientras la app está abierta.
func (h *Hub) learn(ctx context.Context) {
	wait := 20 * time.Second // al arrancar, primero se sincroniza
	for {
		select {
		case <-time.After(wait):
		case <-h.wake:
		case <-ctx.Done():
			return
		}
		wait = 20 * time.Minute
		if !h.auto() {
			continue
		}
		for _, step := range []func() (bool, error){
			func() (bool, error) { return h.fill(time.Now()) },
			func() (bool, error) { return h.study(ctx, 2*time.Second) },
		} {
			changed, err := step()
			if errors.Is(err, errBusy) {
				wait = 5 * time.Minute
			} else if err != nil && ctx.Err() == nil {
				h.emitError(fmt.Errorf("las fichas no se han podido poner al día: %w", err))
			}
			if changed {
				h.sendPeople()
			}
		}
	}
}

// hint resume lo deducido de una persona. everything=false deja fuera los chats que la IA no ve.
func (h *Hub) hint(p Person, c clues, everything bool) string {
	votes, topics, mine := map[string]int{}, []string{}, []string{}
	for _, a := range h.linked() {
		for _, n := range p.Numbers {
			if _, ok := a.store.GetChat(n.JID); !ok && !everything {
				continue
			}
			i := c.seen[a.id+" "+n.JID]
			if i.Kind != "" {
				votes[i.Kind] += i.Texts
			}
			topics = append(topics, i.Topics...)
			mine = append(mine, a.store.Mine(n.JID, 60)...)
		}
	}
	var out []string
	kind := ""
	for _, r := range relations {
		if votes[r] > votes[kind] {
			kind = r
		}
	}
	// Quien comparte un grupo de trabajo trabaja con el usuario, aunque en privado hablen de otra cosa.
	if kind != kindWork && slices.ContainsFunc(p.Numbers, func(n Number) bool { return c.mates[n.JID] }) {
		switch kind {
		case "", "comercio":
			kind = kindWork
		default:
			kind = kindWork + " y " + kind
		}
	}
	if kind != "" {
		out = append(out, "relación probable: "+kind)
	}
	if topics = tidy(topics, c.names); len(topics) > 0 {
		out = append(out, "temas: "+strings.Join(topics[:min(len(topics), 8)], ", "))
	}
	if s := style(mine); s != "" {
		out = append(out, "le escribes "+s)
	}
	return strings.Join(out, " · ")
}

func parseBy(s string) map[string]string {
	by := map[string]string{}
	if json.Unmarshal([]byte(s), &by) != nil || by == nil {
		return map[string]string{}
	}
	return by
}

// edited guarda lo que el usuario cambia en la app y anota qué campos son suyos desde ahora.
func (h *Hub) edited(p Person) error {
	h.peopleMu.Lock()
	defer h.peopleMu.Unlock()
	old, exists := h.people.Get(p.ID)
	p.By = old.By
	if p.By == nil {
		p.By = map[string]string{}
	}
	if exists {
		mark := func(k string, changed bool) {
			if changed {
				p.By[k] = byUser
			}
		}
		mark("name", p.Name != old.Name)
		mark("aliases", p.Aliases != old.Aliases)
		mark("about", p.About != old.About)
		mark("numbers", len(p.Numbers) != len(old.Numbers) || slices.ContainsFunc(p.Numbers, func(n Number) bool { return !old.has(n.JID) }))
		for _, a := range h.linked() {
			mark("route:"+a.id, p.Routes[a.id] != old.Routes[a.id])
		}
	}
	return h.people.Save(p)
}
