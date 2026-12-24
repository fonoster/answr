package en

import "github.com/fonoster/answr/nlu/lang"

var names = lang.Names{
	Strong: lang.NewPhrases("my|the name is", "my|the names", "name is", "under the name of?", "his|her|their|full name is", "his|her|full names"),
	Middle: lang.NewPhrases("this is", "under", "put it under", "its under"),
	Weak:   lang.NewPhrases("its", "it is", "thats", "that is", "that would be", "im", "i am", "its|it for", "it is for", "for"),
	Most:   3,

	Everyday: lang.NewWords(`a an the and or but if because cause as at on in of to from with without under over about by for off out up down into
		i im ive id ill me my mine myself we were weve our us you your yours youre youve he hes his him she shes her they theyre their them it its
		this that thats these those here theres there who whos whose what whats when where wheres why how hows which
		is isnt are arent was wasnt be been being am do does did doesnt dont didnt done doing has have had having hasnt havent can cant cannot could
		couldnt will wont would wouldnt should shouldnt shall may might must let lets go going gone goes gonna gotta wanna come coming came get
		gets getting got give giving given take takes taking took make making made need needs needed want wants wanted like liked likes love know
		knows knew think thinking thought guess mean means meant say says said saying tell told ask asked asking see seeing saw look looking looks
		call calls called calling try trying tried hope hoping wait waiting hold hang holding stop start started leave leaving keep put use used
		using work works working worked talk talking speak speaking spoke hear heard hearing listen repeat remember forgot forget understand help
		pay paying find found move moving change changing changed cancel canceling cancelling reschedule rescheduling confirm confirming schedule
		scheduling book booked booking check checking checked bring bringing show pick fix send sent feel feeling feels happen happened seem seems
		sound sounds drive driving walk running run home live living stay eat eating hurt hurts hurting broke broken bleeding
		not no yes yeah yep yup yea nope nah okay ok sure right correct incorrect wrong fine good better best great perfect excellent awesome
		wonderful lovely amazing nice cool terrible horrible bad worse awful hard easy simple difficult important urgent serious ready available
		free busy able late early quick quickly slow fast long short new old big small little same different other another else only just even also
		too very really pretty quite almost maybe perhaps probably possibly actually basically exactly absolutely definitely certainly honestly
		still already again yet ever never always sometimes often once twice soon later now then today tonight tomorrow yesterday morning
		afternoon evening night noon midday midnight day days week weeks month months year years hour hours minute minutes second seconds sec time
		times moment while weekend monday tuesday wednesday thursday friday saturday sunday mondays tuesdays wednesdays thursdays fridays saturdays
		sundays january february october november december christmas thanksgiving easter
		zero one two three four five six seven eight nine ten eleven twelve thirteen fourteen fifteen sixteen seventeen eighteen nineteen twenty
		thirty forty fifty sixty seventy eighty ninety hundred thousand half quarter past oclock pm first last third next previous
		please thanks thank sorry pardon excuse hi hello hey bye goodbye well so oh ah um uh er hmm huh wow dear honey buddy guys sir maam madam
		more less most much many few some any all both each every none nothing nobody anything anyone anybody something someone somebody everything
		everyone everybody whatever whenever whichever lot lots bit kind sort thing things stuff way part whole rest number numbers
		mind problem problems issue issues question questions answer trouble emergency reason case idea point matter chance favor order
		visit visits appointment appointments reservation opening openings slot slots option options patient patients insurance dental dentist
		dentists doctor doctors clinic office hygienist assistant receptionist staff cleaning cleanings checkup exam whitening filling fillings
		crown braces tooth teeth toothache gum gums pain ache pains infection medication medicine surgery root canal xray xrays treatment allergic
		allergy allergies interested worried nervous scared afraid pregnant sick tired confused surprised happy glad excited sensitive swollen
		embarrassing kidding joking lost stuck driving
		plan plans plus coverage covered cost costs price prices payment money card cash bill billing account file record records list system
		email phone address street parking park traffic bus car school class job meeting lunch dinner family friend friends kid kids child
		children son sons daughter daughters wife husband mother mom father dad brother sister baby boy girl man woman lady person people partner
		spouse grandmother grandfather grandson granddaughter aunt uncle cousin boss neighbor myself himself herself
		name names surname spelled spelt spell spelling misspelled misspelt letter letters capital hyphen dash apostrophe space double
		anonymous private personal none unknown regarding concerning actually instead except until till before after since during around near
		circumstances stress control construction review age english spanish okay alright goodness god
		representative operator agent robot human machine complicated confidential raining snowing depends forget forgetting necessary simple louder
		slower clearer personally seriously literally obviously totally completely fully clearly frankly generally usually hopefully unfortunately
		ridiculous annoying frustrating frustrated annoyed upset angry bored boring funny strange weird expensive cheap painful terrified relieved
		outside inside upstairs downstairs home away abroad town city country state place area north south east west left side front back top bottom
		retired unemployed married divorced single widowed disabled deaf blind elderly adult teenager student teacher member customer client caller
		broken chipped cracked loose infected bleeding throbbing implant implants denture dentures veneer veneers retainer invisalign gingivitis
		consultation extraction polish polishing emergency estimate quote refund receipt prescription record records website internet message voice
		voicemail connection signal volume line breaking static noise noisy loud quiet cold hot warm rain snow weather labor holiday holidays vacation
		birthday anniversary bird company idea huh mhm uhhuh mmhmm hmm course cancelled canceled finished ended perfecto pretty sleeping
		kindly understood gotcha roger noted deal sweet neat thankyou cheers welcome congratulations blessings correctly normally regular
		standard basic full empty double pleased charge charged fee fees insurance medicare medicaid copay deductible network policy
		spanish french german chinese english language accent hearing listening trying wondering hoping planning thinking considering getting becoming
		having being moving walking parked parking confusing disappointing exhausting exciting surprising overdue due pending damn hell whoa oops`),
	Also:      lang.NewWords("will may an do so he you to in early day best good love little long english north south east west french price case cash bird snow noble"),
	Particles: lang.NewWords("de del della di da dos das do du la las los el al van von der den ter bin ibn bint abu st y"),
	Given:     lang.NewWords("van al den la st y"),
	Titles:    lang.NewWords("mr mrs ms miss mister dr doctor prof professor"),
	Short:     lang.NewWords("mr mrs ms dr prof st"),
	Own:       "'s",
	Kin: lang.NewWords("mother mom father dad parent parents son daughter wife husband brother sister friend assistant secretary boss partner spouse",
		"grandmother grandfather grandma grandpa aunt uncle cousin nurse caregiver guardian neighbor roommate girlfriend boyfriend office"),
	Firms: lang.NewWords("pharmacy bank clinic hospital dental dentistry orthodontics insurance healthcare health company corporation inc llc services",
		"service center centre group lab labs laboratory associates foundation university college school church hotel restaurant store shop studio agency solutions"),

	Filler: lang.NewWords("oh ah sure yes yeah yep yup ok okay alright um uh er hmm well now so hi hello hey no nope actually sorry please thanks thank wait maam sir",
		"here speaking again dear buddy right correct"),
	Breaks: lang.NewWords("and but"),
	Refuse: lang.NewWords("not"),
	Fix:    lang.NewWords("no sorry wait mean actually correction"),
	Seeks: lang.NewWords("looking waiting asking searching ready time pay paying paid covered good bad reason need here what how that room place",
		"it not think"),
	Goes: lang.NewWords("to about in of with that because if at on by when than"),

	Labels: []lang.Label{
		{After: lang.NewPhrases("last|family|sur name is?", "last|family names", "surname is?", "surnames"), Part: lang.Surname},
		{After: lang.NewPhrases("first|given name is?", "first|given names"), Part: lang.Given},
		{After: lang.NewPhrases("name is", "names"), Part: lang.Given, Weak: true},
	},
	Is: lang.NewWords("is names surnames"),

	Spelling:  lang.NewWords("its it is thats that with a an the my name names first last surname spelled spelling spell letters letter capital space for me you"),
	Naming:    lang.NewWords("a an with letter"),
	About:     lang.NewWords("name names surname lastname"),
	NotAbout:  lang.NewPhrases("of"),
	Mistake:   lang.NewWords("not isnt wasnt arent wrong incorrect misspelled misspelt mispronounced mistake error typo"),
	Fine:      lang.NewWords("right fine good correct ok okay great perfect"),
	Withheld:  lang.NewWords("give giving gave say share tell need have remember know sure"),
	Pointing:  lang.NewWords("my the that this it its is thats was just first last completely totally quite right correct all"),
	Misspelt:  lang.NewPhrases("you spelled|spelt|spell|wrote it|that", "its|thats|it|that is? spelled|spelt"),
	OtherName: lang.NewWords("other"),
}

// Names are of many origins, so a name can have particles in English too.
func (english) Names() *lang.Names { return &names }

var pronoun = lang.NewPhrases("think|said|mean|meant|want|need|have|guess|would|am|told|believe")

// Letter reads "s", "f as in Frank", "f for Frank" or "double t".
func (english) Letter(w lang.Written, i int) (letters string, to int) {
	switch {
	case w.Is(i, "apostrophe"):
		return "'", i + 1
	case w.Is(i, "hyphen", "dash"):
		return "-", i + 1
	case w.Is(i, "double") && w.Stop(i+1) == 0 && w.Is(i+1, "u", "you"):
		return "w", i + 2
	case w.Is(i, "double") && w.Stop(i+1) == 0 && isLetter(w.Text(i+1)):
		return w.Text(i+1) + w.Text(i+1), i + 2
	case !isLetter(w.Text(i)), w.Is(i, "a") && w.Stop(i) == 0 && w.Is(i-1, "with"), w.Is(i, "i") && w.After(i+1, pronoun):
		return "", 0
	}
	to = i + 1
	if example := w.Is(to, "as") && w.Is(to+1, "in"); example && w.Text(to+2) != "" {
		to += 3
	} else if w.Stop(to) == 0 && w.Is(to, "for", "like") && len(w.Text(to+1)) > 1 {
		to += 2
	}
	return w.Text(i), to
}

func isLetter(word string) bool { return len(word) == 1 && word[0] >= 'a' && word[0] <= 'z' }
