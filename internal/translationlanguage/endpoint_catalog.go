package translationlanguage

// Google codes come from KOReader translator.lua, which documents the same gtx
// endpoint and its extracted 2025-10-03 web language list (249 entries).
const googleEndpointCodes = `
aa ab ace ach af ak alz am ar as av awa ay az ba bal ban bbc bci be bem ber ber-Latn bew bg bho bik bm bm-Nkoo bn ` +
	`bo br bs bts btx bua ca ce ceb cgg ch chk chm ckb cnh co crh crh-Latn crs cs cv cy da de din doi dov dv dyu dz ` +
	`ee el ` +
	`en eo es et eu fa fa-AF
ff fi fj fo fon fr fr-CA fur fy ga gaa gl gn gom gu gv ha haw he hi hil hmn hr hrx ht hu hy iba id ig ilo is it iu ` +
	`iu-Latn ja
jam jw ka kac kek kg kha kk kl km kn ko kr kri ktu ku kv ky la lb lg li lij lmo ln lo lt ltg lua luo lus lv mad mai ` +
	`mak mam mfe mg mh mi min mk ml mn mni-Mtei mr ms ms-Arab mt mwr my ndc-ZW ne new nhe nl no nr nso nus
ny oc om or os pa pa-Arab pag pam pap pl ps pt pt-PT qu rn ro rom ru rw sa sah sat sat-Latn scn sd se sg shn si sk ` +
	`sl sm sn so sq sr ss st su sus sv sw szl ta tcy te tet tg th ti tiv tk tl tn to tpi tr trp ts tt tum ty tyv udm ` +
	`ug uk ur uz ve vec vi war wo xh yi yo yua yue zap zh zh-Hans zh-Hant zu`

// Bing codes come from Textractor's Bing Translate consumer table, which uses
// the same bing.com translator bootstrap and ttranslatev3 endpoint.
const bingEndpointCodes = `
af sq am ar hy as az bn bs bg yue ca zh-Hans zh-Hant hr cs da prs nl en et fj fil fi fr fr-CA de el gu ht he hi mww ` +
	`hu is id iu ga it ja kn kk km tlh-Latn ko ku kmr lo lv mg ms ml mt mi mr my ne nb or ps fa pl pt pt-PT pa otq ` +
	`ro ru sm sr-Cyrl sr-Latn sk sl es sw sv ty ta te th ti to tr uk ur vi cy yua`

// Yandex names come from its mobile app's supported-languages inventory, mapped
// to ISO/BCP 47 language IDs. `emj` is confirmed by a same-endpoint Android consumer;
// pt/zh variants follow the pinned adapter's documented hotpatches.
// https://www.yandex.com/support/translate-app/en/supported-langs
const yandexEndpointCodes = `af am ar az ba be bg bn bs ca ceb chm cs cv cy da de el emj en eo es et eu fa fi fr ga ` +
	`gd gl gu he hi hr ht hu hy id is it ja jv ka kk km kn ko ky la lb lo lt lv mg mi mk ml mn mr mrj ms mt my ne ` +
	`nl no pa pap pl pt pt-BR pt-PT ro ru sah si sjn sk sl sq sr su sv sw ta te tg th tl tr tt udm uk ur uz vi xh ` +
	`yi zh zh-Hans`
