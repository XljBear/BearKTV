package media

import (
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"homektv/internal/model"
)

// 常见文件名分隔符：半角/全角连字符、破折号、空格、全角空格、下划线、波浪号、&（双人对唱/合辑连接符）及常见中英文标点
var titleSepRe = regexp.MustCompile(`[\s\x{3000}\-－–—_~、，,;；|/＋+&＆]+`)
var titleEdgeTrim = " \t\u3000-－–—_~、，,;；|/＋+&＆"

// isAmpSep 判断分隔符是否为 & / ＆（允许两侧带空格），用于识别「张三&李四」这类合唱歌手组
func isAmpSep(sep string) bool {
	s := strings.TrimSpace(sep)
	if s == "" {
		return false
	}
	for _, r := range s {
		if r != '&' && r != '＆' {
			return false
		}
	}
	return true
}

// ImportMeta 扫描导入新文件时自动推断出的元数据（MD5 可选，用于避免重复计算）
type ImportMeta struct {
	Title     string
	ArtistIDs []int64
	MD5       string
	Languages []string
}

type pendingFile struct {
	rel  string
	md5  string
	size int64
}

type titlePart struct {
	text  string
	isSep bool
	isAmp bool // 分隔符为 & / ＆
}

type nameChunk struct {
	text     string
	index    int // 在 titlePart 切片中的下标
	ampGroup int // >0 表示属于文件名开头由 & 连接的歌手组
}

type artistIndex struct {
	exact map[string]model.Artist
	norm  map[string]model.Artist
}

func newArtistIndex(list []model.Artist) *artistIndex {
	idx := &artistIndex{exact: map[string]model.Artist{}, norm: map[string]model.Artist{}}
	for _, a := range list {
		if name := strings.TrimSpace(a.Name); name != "" {
			idx.exact[name] = a
		}
		if key := model.NormalizeArtist(a.Name); key != "" {
			idx.norm[key] = a
		}
	}
	return idx
}

func (idx *artistIndex) lookup(name string) (model.Artist, bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		return model.Artist{}, false
	}
	if a, ok := idx.exact[name]; ok {
		return a, true
	}
	if key := model.NormalizeArtist(name); key != "" {
		if a, ok := idx.norm[key]; ok {
			return a, true
		}
	}
	return model.Artist{}, false
}

func splitTitleParts(title string) []titlePart {
	locs := titleSepRe.FindAllStringIndex(title, -1)
	parts := []titlePart{}
	pos := 0
	for _, loc := range locs {
		if loc[0] > pos {
			parts = append(parts, titlePart{text: title[pos:loc[0]]})
		}
		sep := title[loc[0]:loc[1]]
		parts = append(parts, titlePart{text: sep, isSep: true, isAmp: isAmpSep(sep)})
		pos = loc[1]
	}
	if pos < len(title) {
		parts = append(parts, titlePart{text: title[pos:]})
	}
	return parts
}

func titleChunks(parts []titlePart) []nameChunk {
	// 只标记文件名开头由 & 连接的连续歌手组（如「刘德华&梁朝伟-无间道」），
	// 避免把歌名里的 &（如「歌手 - A&B」）误判为歌手
	groupOf := map[int]int{}
	i := 0
	for i < len(parts) && parts[i].isSep {
		i++
	}
	if i < len(parts) && !parts[i].isSep {
		j := i
		joined := false
		for j+2 < len(parts) && parts[j+1].isAmp && !parts[j+2].isSep {
			joined = true
			j += 2
		}
		if joined {
			for k := i; k <= j; k += 2 {
				groupOf[k] = 1
			}
		}
	}
	out := []nameChunk{}
	for i, p := range parts {
		if !p.isSep && p.text != "" {
			out = append(out, nameChunk{text: p.text, index: i, ampGroup: groupOf[i]})
		}
	}
	return out
}

// stripChunks 从文件名中剔除命中的歌手片段及其紧邻的一个分隔符，保留剩余部分的原始排版。
// 命中 & 歌手组中任意一个成员时，整组一并剔除，避免把同组其他歌手留在歌名里。
func stripChunks(parts []titlePart, remove map[int]bool) string {
	chunks := titleChunks(parts)
	chunkByIndex := map[int]nameChunk{}
	for _, c := range chunks {
		chunkByIndex[c.index] = c
	}
	delChunk := map[int]bool{}
	for idx := range remove {
		c, ok := chunkByIndex[idx]
		if !ok {
			continue
		}
		for _, other := range chunks {
			if other.index == idx || (c.ampGroup > 0 && other.ampGroup == c.ampGroup) {
				delChunk[other.index] = true
			}
		}
	}
	del := make([]bool, len(parts))
	for idx := range delChunk {
		del[idx] = true
	}
	// 组内 & 分隔符一并删除
	for i, p := range parts {
		if p.isAmp && i > 0 && i+1 < len(parts) && del[i-1] && del[i+1] {
			del[i] = true
		}
	}
	// 每个删除块两端各去掉紧邻的一个普通分隔符
	for start := 0; start < len(parts); {
		if !del[start] {
			start++
			continue
		}
		end := start
		for end+1 < len(parts) && del[end+1] {
			end++
		}
		if start-1 >= 0 && parts[start-1].isSep && !parts[start-1].isAmp {
			del[start-1] = true
		}
		if end+1 < len(parts) && parts[end+1].isSep && !parts[end+1].isAmp {
			del[end+1] = true
		}
		start = end + 1
	}
	var b strings.Builder
	for i, p := range parts {
		if !del[i] {
			b.WriteString(p.text)
		}
	}
	return strings.Trim(b.String(), titleEdgeTrim)
}

// stripArtistSubstring 目录名已确定为歌手但文件名未按分隔符独立出现歌手名时，剔除首次出现的歌手子串
func stripArtistSubstring(title, artistName string) (string, bool) {
	if len([]rune(artistName)) < 2 {
		return title, false
	}
	if i := strings.Index(title, artistName); i >= 0 {
		out := strings.Trim(title[:i]+title[i+len(artistName):], titleEdgeTrim)
		if out != "" {
			return out, true
		}
	}
	return title, false
}

// 明显不是歌手名的常见歌名/歌词/标记词（大小写不敏感）
var nonArtistWords = map[string]bool{
	// 英文高频歌词与歌名用词
	"love": true, "baby": true, "yeah": true, "oh": true, "ooh": true, "aah": true,
	"my": true, "the": true, "a": true, "an": true, "you": true, "your": true,
	"me": true, "we": true, "us": true, "it": true, "is": true, "not": true,
	"no": true, "yes": true, "ok": true, "okay": true, "hey": true, "hello": true,
	"and": true, "or": true, "but": true, "for": true, "with": true, "feat": true,
	"ft": true, "vs": true, "duet": true, "of": true, "in": true, "on": true, "at": true, "to": true,
	"all": true, "one": true, "two": true, "three": true, "again": true,
	"forever": true, "tonight": true, "today": true, "yesterday": true, "tomorrow": true,
	"star": true, "stars": true, "moon": true, "sun": true, "rain": true, "sky": true,
	"blue": true, "red": true, "white": true, "black": true, "green": true, "pink": true,
	"night": true, "day": true, "time": true, "life": true, "world": true, "home": true,
	"heart": true, "dream": true, "dreams": true, "song": true, "songs": true,
	"music": true, "live": true, "remix": true, "cover": true, "karaoke": true,
	"ktv": true, "mv": true, "hd": true, "official": true, "video": true,
	"audio": true, "version": true, "instrumental": true, "classic": true,
	"best": true, "new": true, "old": true, "free": true, "true": true, "real": true,
	"feel": true, "feeling": true, "kiss": true, "dance": true, "party": true,
	"rock": true, "pop": true, "jazz": true, "happy": true, "sad": true,
	"lonely": true, "sweet": true, "crazy": true, "beautiful": true, "pretty": true,
	"angel": true, "girl": true, "boy": true, "man": true, "woman": true,
	"friend": true, "friends": true, "always": true, "never": true, "maybe": true,
	"please": true, "sorry": true, "thanks": true, "want": true, "need": true,
	"let": true, "go": true, "come": true, "back": true, "down": true, "up": true,
	"out": true, "here": true, "there": true, "what": true, "who": true, "why": true,
	// 中文常见标记词
	"伴奏": true, "原唱": true, "合唱": true, "群星": true, "国语": true, "粤语": true,
	"英语": true, "日语": true, "韩语": true, "闽南语": true, "现场": true, "演唱会": true,
	"高清": true, "纯音乐": true, "舞曲": true, "串烧": true, "情歌": true, "新歌": true,
	"老歌": true, "翻唱": true, "经典": true, "精选": true, "独唱": true, "对唱": true,
	"主题曲": true, "片尾曲": true, "插曲": true, "音乐": true, "歌曲": true,
}

// validInferToken 过滤明显不适合作为新歌手名的片段（单字、纯数字、过长片段、常见非歌手词等）
func validInferToken(s string) bool {
	rs := []rune(s)
	if len(rs) < 2 || len(rs) > 12 {
		return false
	}
	if nonArtistWords[strings.ToLower(strings.TrimSpace(s))] {
		return false
	}
	for _, r := range rs {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

// commonChineseSurnames 常见中文姓氏，用于判断单文件（计数=1）的首段是否像人名
var commonChineseSurnames = map[rune]bool{
	'赵': true, '钱': true, '孙': true, '李': true, '周': true, '吴': true, '郑': true, '王': true,
	'冯': true, '陈': true, '褚': true, '卫': true, '蒋': true, '沈': true, '韩': true, '杨': true,
	'朱': true, '秦': true, '尤': true, '许': true, '何': true, '吕': true, '施': true, '张': true,
	'孔': true, '曹': true, '严': true, '华': true, '金': true, '魏': true, '陶': true, '姜': true,
	'戚': true, '谢': true, '邹': true, '喻': true, '柏': true, '水': true, '窦': true, '章': true,
	'云': true, '苏': true, '潘': true, '葛': true, '奚': true, '范': true, '彭': true, '郎': true,
	'鲁': true, '韦': true, '昌': true, '马': true, '苗': true, '凤': true, '花': true, '方': true,
	'俞': true, '任': true, '袁': true, '柳': true, '酆': true, '鲍': true, '史': true, '唐': true,
	'费': true, '廉': true, '岑': true, '薛': true, '雷': true, '贺': true, '倪': true, '汤': true,
	'滕': true, '殷': true, '罗': true, '毕': true, '郝': true, '邬': true, '安': true, '常': true,
	'乐': true, '于': true, '时': true, '傅': true, '皮': true, '卞': true, '齐': true, '康': true,
	'伍': true, '余': true, '元': true, '卜': true, '顾': true, '孟': true, '平': true, '黄': true,
	'穆': true, '萧': true, '尹': true, '姚': true, '邵': true, '湛': true, '汪': true, '祁': true,
	'毛': true, '禹': true, '狄': true, '米': true, '贝': true, '明': true, '臧': true, '计': true,
	'伏': true, '成': true, '戴': true, '谈': true, '宋': true, '茅': true, '庞': true, '熊': true,
	'纪': true, '舒': true, '屈': true, '项': true, '祝': true, '董': true, '梁': true, '杜': true,
	'阮': true, '蓝': true, '闵': true, '席': true, '季': true, '麻': true, '强': true, '贾': true,
	'路': true, '娄': true, '危': true, '江': true, '童': true, '颜': true, '郭': true, '梅': true,
	'盛': true, '林': true, '刁': true, '钟': true, '徐': true, '邱': true, '骆': true, '高': true,
	'夏': true, '蔡': true, '田': true, '樊': true, '胡': true, '凌': true, '霍': true, '虞': true,
	'万': true, '支': true, '柯': true, '昝': true, '管': true, '卢': true, '莫': true, '经': true,
	'房': true, '裘': true, '缪': true, '干': true, '解': true, '应': true, '宗': true, '丁': true,
	'宣': true, '邓': true, '郁': true, '单': true, '杭': true, '洪': true, '包': true, '诸': true,
	'左': true, '石': true, '崔': true, '吉': true, '钮': true, '龚': true, '程': true, '嵇': true,
	'邢': true, '滑': true, '裴': true, '陆': true, '荣': true, '翁': true, '荀': true, '羊': true,
	'惠': true, '甄': true, '曲': true, '家': true, '封': true, '芮': true, '羿': true, '储': true,
	'靳': true, '汲': true, '邴': true, '糜': true, '松': true, '井': true, '段': true, '富': true,
	'巫': true, '乌': true, '焦': true, '巴': true, '弓': true, '牧': true, '隗': true, '山': true,
	'谷': true, '车': true, '侯': true, '宓': true, '蓬': true, '全': true, '郗': true, '班': true,
	'仰': true, '秋': true, '仲': true, '伊': true, '宫': true, '宁': true, '仇': true, '栾': true,
	'暴': true, '甘': true, '钭': true, '厉': true, '戎': true, '祖': true, '武': true, '符': true,
	'刘': true, '景': true, '詹': true, '束': true, '龙': true, '叶': true, '幸': true, '司': true,
	'韶': true, '郜': true, '黎': true, '蓟': true, '薄': true, '印': true, '宿': true, '白': true,
	'怀': true, '蒲': true, '邰': true, '从': true, '鄂': true, '索': true, '咸': true, '籍': true,
	'赖': true, '卓': true, '蔺': true, '屠': true, '蒙': true, '池': true, '乔': true, '阴': true,
	'胥': true, '能': true, '苍': true, '双': true, '闻': true, '莘': true, '党': true, '翟': true,
	'谭': true, '贡': true, '劳': true, '逄': true, '姬': true, '申': true, '扶': true, '堵': true,
	'冉': true, '宰': true, '郦': true, '雍': true, '却': true, '璩': true, '桑': true, '桂': true,
	'濮': true, '牛': true, '寿': true, '通': true, '边': true, '扈': true, '燕': true, '冀': true,
	'郏': true, '浦': true, '尚': true, '农': true, '温': true, '别': true, '庄': true, '晏': true,
	'柴': true, '瞿': true, '阎': true, '充': true, '慕': true, '连': true, '茹': true, '习': true,
	'宦': true, '艾': true, '鱼': true, '容': true, '向': true, '古': true, '易': true, '慎': true,
	'戈': true, '廖': true, '庾': true, '终': true, '暨': true, '居': true, '衡': true, '步': true,
	'都': true, '耿': true, '满': true, '弘': true, '匡': true, '国': true, '文': true, '寇': true,
	'广': true, '禄': true, '阙': true, '东': true, '欧': true, '殳': true, '沃': true, '利': true,
	'蔚': true, '越': true, '夔': true, '隆': true, '师': true, '巩': true, '厍': true, '聂': true,
	'晁': true, '勾': true, '敖': true, '融': true, '冷': true, '訾': true, '辛': true, '阚': true,
	'那': true, '简': true, '饶': true, '空': true, '曾': true, '毋': true, '沙': true, '养': true,
	'鞠': true, '须': true, '丰': true, '巢': true, '关': true, '蒯': true, '相': true, '查': true,
	'后': true, '荆': true, '红': true, '游': true, '竺': true, '权': true, '逯': true, '盖': true,
	'益': true, '桓': true, '公': true, '晋': true, '楚': true, '闫': true, '法': true, '汝': true,
	'涂': true, '钦': true, '岳': true, '帅': true, '缑': true, '亢': true, '况': true, '郇': true,
	'牟': true, '佘': true, '佴': true, '赏': true, '墨': true, '哈': true, '谯': true, '笪': true,
	'年': true, '爱': true, '阳': true, '佟': true, '言': true, '福': true, '鲜': true,
	'由': true, '阿': true, '本': true,
}

var compoundChineseSurnames = []string{
	"欧阳", "太史", "端木", "上官", "司马", "东方", "独孤", "南宫", "万俟", "闻人",
	"夏侯", "诸葛", "尉迟", "公羊", "赫连", "澹台", "皇甫", "宗政", "濮阳", "公冶",
	"太叔", "申屠", "公孙", "慕容", "仲孙", "钟离", "长孙", "宇文", "司徒", "鲜于",
	"司空", "闾丘", "子车", "亓官", "司寇", "巫马", "公西", "颛孙", "壤驷", "公良",
	"漆雕", "乐正", "宰父", "谷梁", "拓跋", "夹谷", "轩辕", "令狐", "段干", "百里",
	"呼延", "东郭", "南门", "羊舌", "微生", "梁丘", "左丘", "东门", "西门", "南荣",
}

// 明显不是人名的纯汉字片段，避免如「王老吉」「陈年」等被误判
var nonPersonWords = map[string]bool{
	"王老吉": true, "张牙舞爪": true, "李代桃僵": true, "陈年": true, "白金": true,
	"高音": true, "和平": true, "万里": true, "金曲": true, "银色": true, "蓝色": true,
	"红色": true, "黑色": true, "白色": true, "黄色": true, "绿色": true, "紫色": true,
	"林海": true, "草原": true, "山河": true, "天下": true, "人间": true, "今生": true,
	"来世": true, "爱情": true, "友情": true, "亲情": true, "心情": true, "光阴": true,
}

// 人名中不会出现的常见虚词/助词，避免「王的小」「李来了」等被误判
var nonPersonRunes = map[rune]bool{
	'的': true, '了': true, '着': true, '过': true, '吧': true, '啊': true, '呀': true,
	'吗': true, '呢': true, '嘛': true, '们': true, '个': true, '这': true, '那': true,
	'是': true, '不': true, '有': true, '在': true, '和': true, '与': true, '很': true,
	'都': true, '就': true, '也': true, '还': true, '把': true, '被': true, '给': true,
}

// looksLikePersonName 判断片段是否像中文人名：2~4 个纯汉字、以常见姓氏（含复姓）开头，
// 且不含常见虚词、不在非人名词表中。
func looksLikePersonName(s string) bool {
	rs := []rune(strings.TrimSpace(s))
	if len(rs) < 2 || len(rs) > 4 {
		return false
	}
	for _, r := range rs {
		if !unicode.Is(unicode.Han, r) || nonPersonRunes[r] {
			return false
		}
	}
	if nonPersonWords[string(rs)] {
		return false
	}
	for _, c := range compoundChineseSurnames {
		cr := []rune(c)
		if len(rs) > len(cr) && strings.HasPrefix(string(rs), c) {
			return true
		}
	}
	return commonChineseSurnames[rs[0]]
}

// resolveAmpGroup 为「A&B」歌手组中尚未入库的成员创建歌手并关联，
// 使合唱文件名拆成多个独立歌手，而不是把整串当成一个歌手名
func (s *Scanner) resolveAmpGroup(chunks []nameChunk, idx *artistIndex, addArtist func(int64), remove map[int]bool) {
	for _, c := range chunks {
		if c.ampGroup == 0 || !validInferToken(c.text) {
			continue
		}
		if _, ok := idx.lookup(c.text); ok {
			continue
		}
		a, err := s.store.GetOrCreateArtist(c.text)
		if err != nil {
			continue
		}
		idx.exact[c.text] = a
		if key := model.NormalizeArtist(c.text); key != "" {
			idx.norm[key] = a
		}
		addArtist(a.ID)
		remove[c.index] = true
	}
}

type inferCandidate struct {
	rel    string
	stem   string
	parts  []titlePart
	chunks []nameChunk
	md5    string
}

// planNewFiles 按三级规则为本次新发现的媒体文件推断歌名与歌手：
//  1. 上级目录名是已存在歌手 → 目录内全部关联，并剔除文件名中的歌手与分隔符
//  2. 文件名按常见分隔符拆分后存在已存在歌手 → 关联并剔除歌手与分隔符
//  3. 以上都找不到时，对本批次未命中文件的各片段做精确计数，出现 >= 2 次的片段作为新歌手创建；
//     另外计数为 1 时，若首个片段符合中文人名特征（且至少有一个分隔符、剔除后仍有歌名），也创建新歌手关联
func (s *Scanner) planNewFiles(files []pendingFile) (map[string]ImportMeta, error) {
	plans := map[string]ImportMeta{}
	if len(files) == 0 {
		return plans, nil
	}
	artists, err := s.store.ListArtists("")
	if err != nil {
		return plans, err
	}
	idx := newArtistIndex(artists)

	unresolved := []*inferCandidate{}

	for _, f := range files {
		stem := strings.TrimSuffix(filepath.Base(f.rel), filepath.Ext(f.rel))
		dirName := filepath.Base(filepath.Dir(f.rel))
		meta := ImportMeta{MD5: f.md5, Title: stem}
		ids := []int64{}
		seen := map[int64]bool{}
		addArtist := func(id int64) {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}

		// 规则 1：上级目录名匹配已存在歌手
		if dirArtist, ok := idx.lookup(dirName); ok {
			addArtist(dirArtist.ID)
			parts := splitTitleParts(stem)
			chunks := titleChunks(parts)
			remove := map[int]bool{}
			matched := false
			for _, c := range chunks {
				if a, ok := idx.lookup(c.text); ok {
					addArtist(a.ID)
					remove[c.index] = true
					if a.ID == dirArtist.ID {
						matched = true
					}
				}
			}
			if !matched {
				if stripped, ok := stripArtistSubstring(stem, dirArtist.Name); ok {
					stem = stripped
					parts = splitTitleParts(stem)
					chunks = titleChunks(parts)
					remove = map[int]bool{}
					for _, c := range chunks {
						if a, ok := idx.lookup(c.text); ok {
							addArtist(a.ID)
							remove[c.index] = true
						}
					}
				}
			}
			s.resolveAmpGroup(chunks, idx, addArtist, remove)
			title := stripChunks(parts, remove)
			if title == "" {
				title = stem
			}
			if title == "" {
				title = strings.TrimSuffix(filepath.Base(f.rel), filepath.Ext(f.rel))
			}
			meta.Title, meta.ArtistIDs = title, ids
			plans[f.rel] = meta
			continue
		}

		// 规则 2：按分隔符拆分后匹配已存在歌手
		parts := splitTitleParts(stem)
		chunks := titleChunks(parts)
		remove := map[int]bool{}
		for _, c := range chunks {
			if a, ok := idx.lookup(c.text); ok {
				addArtist(a.ID)
				remove[c.index] = true
			}
		}
		s.resolveAmpGroup(chunks, idx, addArtist, remove)
		if len(ids) > 0 {
			title := stripChunks(parts, remove)
			if title == "" {
				title = stem
			}
			meta.Title, meta.ArtistIDs = title, ids
			plans[f.rel] = meta
			continue
		}

		// 规则 3 候选：等待整批计数后再判断
		unresolved = append(unresolved, &inferCandidate{
			rel: f.rel, stem: stem, parts: parts, chunks: chunks, md5: f.md5,
		})
	}

	if len(unresolved) > 0 {
		idsByRel := s.inferNewArtists(unresolved)
		for _, c := range unresolved {
			ids := idsByRel[c.rel]
			if ids == nil {
				ids = []int64{}
			}
			plans[c.rel] = ImportMeta{MD5: c.md5, Title: c.stem, ArtistIDs: ids}
		}
	}
	if err := s.applyDefaultLanguages(plans); err != nil {
		return plans, err
	}
	return plans, nil
}

// applyDefaultLanguages 为关联了纯中文名歌手的自动导入曲目默认设置「国语」
func (s *Scanner) applyDefaultLanguages(plans map[string]ImportMeta) error {
	if len(plans) == 0 {
		return nil
	}
	rows, err := s.store.Query("SELECT id,name FROM artists")
	if err != nil {
		return err
	}
	names := map[int64]string{}
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			rows.Close()
			return err
		}
		names[id] = name
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for rel, meta := range plans {
		for _, id := range meta.ArtistIDs {
			if model.IsAllChinese(names[id]) {
				meta.Languages = []string{"国语"}
				plans[rel] = meta
				break
			}
		}
	}
	return nil
}

// inferNewArtists 执行规则 3：按「跨文件出现次数」统计精确片段，>= 2 个不同文件出现的片段作为新艺人；
// 或者单个文件里首段像中文人名（如「李亮 - 太挑剔」）也创建新艺人。
// 同一文件内重复多次的歌词/副歌（如「Love Love Love」）只计 1 次，避免误判为歌手；
// 同时不做近似/错字合并，同音/近形但字面不同的名字仍是不同艺人。
func (s *Scanner) inferNewArtists(items []*inferCandidate) map[string][]int64 {
	counts := map[string]int{}
	for _, it := range items {
		seen := map[string]bool{}
		for _, c := range it.chunks {
			if !seen[c.text] && validInferToken(c.text) {
				seen[c.text] = true
				counts[c.text]++
			}
		}
	}
	canonicalSet := map[string]bool{}
	for text, n := range counts {
		if n >= 2 {
			canonicalSet[text] = true
		}
	}
	// 文件名开头由 & 连接的歌手组，即使只出现一次也各自建为独立歌手
	for _, it := range items {
		for _, c := range it.chunks {
			if c.ampGroup > 0 && validInferToken(c.text) {
				canonicalSet[c.text] = true
			}
		}
	}
	// 计数为 1 时，文件名首段若像人名（如「李亮 - 太挑剔」），也自动创建并关联
	for _, it := range items {
		if len(it.chunks) < 2 {
			continue
		}
		first := it.chunks[0]
		if counts[first.text] != 1 || !validInferToken(first.text) || !looksLikePersonName(first.text) {
			continue
		}
		if title := stripChunks(it.parts, map[int]bool{first.index: true}); title != "" {
			canonicalSet[first.text] = true
		}
	}
	if len(canonicalSet) == 0 {
		return map[string][]int64{}
	}
	artistIDs := map[string]int64{}
	for name := range canonicalSet {
		a, err := s.store.GetOrCreateArtist(name)
		if err != nil {
			continue
		}
		artistIDs[name] = a.ID
	}

	idsByRel := map[string][]int64{}
	for _, it := range items {
		remove := map[int]bool{}
		ids := []int64{}
		seen := map[int64]bool{}
		for _, c := range it.chunks {
			id, ok := artistIDs[c.text]
			if !ok {
				continue
			}
			remove[c.index] = true
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			idsByRel[it.rel] = []int64{}
			continue
		}
		idsByRel[it.rel] = ids
		if title := stripChunks(it.parts, remove); title != "" {
			it.stem = title
		}
	}
	return idsByRel
}
