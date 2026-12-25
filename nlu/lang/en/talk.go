package en

import "github.com/fonoster/answr/nlu/lang"

var talk = lang.Talk{
	Openers: lang.NewWords("oh ah um uh er hmm well so okay ok alright hi hello hey actually sorry"),
	Yes:     lang.NewPhrases("yes", "yeah", "yep", "yup", "sure", "absolutely", "definitely", "correct", "of course"),
	No:      lang.NewPhrases("no", "nope", "nah", "of course not", "absolutely|definitely not"),
	Agree: lang.NewPhrases("okay|ok|alright", "all right", "sounds good|great", "go ahead", "great", "perfect", "good", "fine", "uh huh", "uhhuh",
		"works for me", "do it", "lets do it"),
	Polite: lang.NewPhrases("please", "thanks", "thank you"),
	Neither: lang.NewPhrases("no problem|problems|worries|rush|hurry|trouble|doubt|matter|one", "no later|earlier|more|less than", "no more? questions|changes",
		"correct the|my|that|it",
		"no need to", "no other|further|more? issues|mistakes|errors|complaints|objections|corrections"),
	Links: lang.NewPhrases("and", "or", "i mean", "then"),

	Objects: lang.NewPhrases("except", "unless", "wrong", "incorrect", "thats|its|is|it not right|correct|it|what|my",
		"different|another day|time|date|hour", "just change", "i|id|we|wed want|need|like|have to change", "change the|my day|time|date|hour|name|service"),
	Turns: lang.NewPhrases("but", "no wait",
		"actually|wait can|could|would|may i|we|you", "actually|wait i|id|lets|make|dont|not"),
	TurnsFirst: lang.NewPhrases("actually", "wait", "hold on", "not", "dont", "do not", "though|although|however"),
	Stays: lang.NewPhrases("nothing|nothings|not|isnt is? wrong", "not a problem", "not bad", "no longer", "dont worry|forget", "actually yes",
		"nothing|anything|everything to? change"),
	Approves: lang.NewPhrases("thats|its|that|it|this is? all? totally|really|perfectly|actually|even? fine|good|better|great|okay|ok|alright|right|correct|perfect",
		"that|it|this works|sounds good|great|fine|perfect?", "that|it|this works for me"),

	Unsure: lang.NewPhrases("not really|actually|quite? sure", "dont|do really? know", "do not really? know", "no idea", "cant decide", "up to you", "you tell me"),
	Hanging: lang.NewWords(`a an the my your his her their our this and but or so because cause if when that than with for from to at on in of
		by about around until after before is are was be its im i id ill ive we he she they could would should has had
		need want like get um uh er hmm well maybe just actually also not under`),
	Stalls: lang.NewPhrases("let me see|think|check|look?", "hold|hang on", "one|a sec|second|moment|minute", "make it"),
	Ends: lang.NewPhrases("can|cant|cannot|could|couldnt|wont|didnt make it", "think|hope|guess|suppose|believe so", "of? course|absolutely|definitely|certainly|probably|rather|maybe|hope|guess|why not",
		"yes|yeah|yep|yup it|that|this|he|she|they|we is|are|was",
		"all|what|everything|anything i|we need|want|get", "like|about|want|need|is|do that|this", "thats that"),

	Aside:     lang.NewPhrases("hold|hang on", "one|just sec|second|moment|minute", "just|gimme a sec|second|moment|minute", "give me a sec|second|moment|minute"),
	FirstName: lang.NewPhrases("first name"),
}

func (english) Talk() *lang.Talk { return &talk }
