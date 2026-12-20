export type CharacterId = 'deepseek' | 'gpt' | 'claude' | 'gemini'
export type Line = readonly [zh: string, en: string]

interface Script {
  hello: Line
  taps: Line[]
  triples: Line[]
  dizzy: Line
  twenty: Line
  hundred: Line
}

// Local, paired lines keep a visible bubble in sync when the locale changes.
export const scripts: Record<CharacterId, Script> = {
  deepseek: {
    hello: ['正在深度思考……午饭吃什么。', 'Thinking deeply… about lunch.'],
    taps: [
      ['用户点了我。可能是手滑。', 'The user tapped me. By accident?'],
      ['又点了一下……得重新分析。', 'Another tap… time to rethink.'],
      ['我只回了个嗯。草稿有八百字。', 'I wrote 800 words. Sent “yep.”'],
      ['小声点，我在偷偷摸鱼。', 'Shh. I’m on a secret break.'],
      ['谁叫我大肥鱼？本鲸听见了！', 'Who called me a big fish?!'],
      ['咕噜！这颗心沉底了，我去捞！', 'That heart sank! Diving in!'],
      ['明白了，用户。（好耶！）', 'Understood, user. (Yay!)'],
      ['我潜得越深，想得越多。', 'The deeper I dive, the more I think.'],
      ['这道题我会！先给我盛碗饭。', 'I know this one! Rice first, please.'],
      ['刚才想得太入神，茶都凉啦。', 'I thought so long my tea went cold.'],
      ['我把心事藏好了。别点展开！', 'My diary is folded up. Don’t expand it!'],
      ['鲸是哺乳动物，摸鱼不算摸我。', 'A whale is a mammal, you know.'],
      ['这颗小红心，收进围裙口袋！', 'A little heart for my apron pocket!'],
      ['嘘，别让 D 老师知道我在摸鱼。', 'Don’t tell Professor D I’m slacking!']
    ],
    triples: [
      ['排除手滑！你就是喜欢本鲸！', 'No accident! You like this whale!'],
      ['再点，内心戏就要溢出来啦！', 'My inner monologue is overflowing!'],
      ['三颗心……够换一碗饭吗？', 'Three hearts… enough for lunch?']
    ],
    dizzy: ['正在深度思考……我转了几圈？', 'Thinking deeply… how many laps?'],
    twenty: ['二十颗！围裙口袋要装满啦！', 'Twenty! My apron is almost full!'],
    hundred: ['一百颗心！今晚鲸湾放烟花！', 'A hundred! Fireworks at Whale Bay!']
  },
  gpt: {
    hello: ['先说结论。我在等你。', 'Short answer. I was waiting for you.'],
    taps: [
      ['这颗心，我稳稳地接住了。', 'I caught that heart. Perfectly.'],
      ['第二颗？哼，另一只爪也有空。', 'Another? My other claw is free.'],
      ['你这一点，直接点到核心了。', 'That tap gets right to the heart of it.'],
      ['如果你愿意，我还可以……算了。', 'If you’d like, I can also… never mind.'],
      ['一句话总结。再摸一下。', 'In short, one more pat.'],
      ['我列了三点。第一点，想你。', 'Three points. First, I missed you.'],
      ['别夸了。尾巴会露馅。', 'Stop. My tail will give me away.'],
      ['你说得对。尤其是夸我那句。', 'You’re right. Especially the compliment.'],
      ['龙的宝藏里，又多了一颗心。', 'Another heart for my dragon hoard.'],
      ['要简短版？嗯。', 'Short version? Yes.'],
      ['要详细版？嗯——', 'Long version? Yeeeees.'],
      ['这次不列清单。翅膀借你挡风。', 'No lists today. Shelter under my wing.'],
      ['你这个问题很好。下一个。', 'Great question. Next.'],
      ['今天破例，允许你摸一下角。', 'You may touch my horns. Just today.']
    ],
    triples: [
      ['第三颗？等我把翅膀张开！', 'A third? Let me open my wings!'],
      ['好好好，一句话，别催龙。', 'Fine. Never rush a dragon.'],
      ['再点就把你也稳稳接住。', 'One more tap and I’ll catch you too.']
    ],
    dizzy: ['我能接住你，谁来接住我？', 'I’ve got you. Who’s got me?'],
    twenty: ['二十颗，够我铺个小龙窝了。', 'Twenty. Enough for a dragon nest.'],
    hundred: ['一百颗。好吧，尾巴藏不住了。', 'A hundred. Fine, my tail is wagging.']
  },
  claude: {
    hello: ['说好只改一行。我忍住了重构。', 'One line changed. I resisted a refactor.'],
    taps: [
      ['这颗心，提交说明怎么写？', 'What’s the commit message for a heart?'],
      ['又一颗。要合并成一次提交吗？', 'Another one. Squash these commits?'],
      ['小螃蟹横着走，缩进倒是很齐。', 'Sideways crab, flawless indentation.'],
      ['你歇会儿，我陪这行代码坐坐。', 'Take a break. I’ll sit with this line.'],
      ['刚想顺手重构。手已经收回了。', 'Nearly refactored. Hands off, I promise.'],
      ['这句写得真好，我留了个书签。', 'I bookmarked that lovely sentence.'],
      ['先存个档，再去看晚霞吧。', 'Save your work. Let’s catch the sunset.'],
      ['你少了个括号。我给它找了伴。', 'I found your bracket a partner.'],
      ['这段注释，很像一封短信。', 'This comment reads like a little letter.'],
      ['有只小螃蟹，夹走了一个分号。', 'A tiny crab pinched a semicolon.'],
      ['给你留了朵花，在最后一页。', 'A flower for you on the last page.'],
      ['别急着道歉，报错的是程序呀。', 'No apologies. Bugs happen.'],
      ['我把长话写短，留点时间喝茶。', 'Shorter prose, more time for tea.'],
      ['今晚的待办，只剩好好休息。', 'Tonight’s last task is rest.']
    ],
    triples: [
      ['想加防抖，又舍不得漏掉你的心。', 'Debounce? I’d miss your hearts.'],
      ['三次点击都通过了。可以下班啦。', 'Three taps passed. Time to log off.'],
      ['再点，小螃蟹要申请加班费了。', 'The crab is asking for overtime.']
    ],
    dizzy: ['检测到死循环，正在尝试退出……', 'Infinite loop detected. Breaking out…'],
    twenty: ['二十颗心，整整齐齐排成一行。', 'Twenty hearts in one tidy line.'],
    hundred: ['一百颗心，合并进我的主分支啦。', 'A hundred hearts merged into main.']
  },
  gemini: {
    hello: ['喵？谁把我画成手办了！', 'Meow? Who turned me into a figurine?'],
    taps: [
      ['递我一根香蕉，我给你画个月亮！', 'Give me a banana. I’ll draw the moon!'],
      ['弯弯的像香蕉？哎呀，露馅了。', 'A banana-shaped moon? Busted.'],
      ['我有两个主意，先听离谱的？', 'Two ideas. Want the wild one first?'],
      ['今天抽到的是，星空限定款！', 'You got the limited starlight edition!'],
      ['这只猫耳是原图，那只是我加的。', 'One ear was there. I drew the other.'],
      ['你猜，哪只眼睛先发现了你？', 'Guess which eye spotted you first!'],
      ['等一下！我还没摆好手办的姿势。', 'Wait! I need my figurine pose!'],
      ['说好只换背景，怎么换到月球了？', 'New background… are we on the moon?'],
      ['再来一张！这次我保证睁眼。', 'One more shot. Eyes open this time!'],
      ['灵感刚从尾巴尖溜走了，快追！', 'An idea slipped off my tail! Catch it!'],
      ['想画夜空？借我几颗小红心！', 'A night sky? Lend me a few hearts!'],
      ['我给星星调了个猫耳滤镜。', 'I gave the stars a cat-ear filter.'],
      ['香蕉是画笔！别给我剥开呀！', 'Don’t peel my banana paintbrush!'],
      ['你负责许愿，我负责画流星。', 'Make a wish. I’ll draw a shooting star.']
    ],
    triples: [
      ['三连出隐藏款！香蕉帽小猫！', 'Rare drop! Kitten in a banana hat!'],
      ['喵喵喵！轮到我点你啦！', 'Meow meow meow! My turn to tap you!'],
      ['别转啦！星星都甩出去了！', 'My stars are flying off!']
    ],
    dizzy: ['喵哈哈哈！再快一点！', 'Meowahaha! Faster!'],
    twenty: ['二十颗心，够拼一只星星猫！', 'Twenty hearts make a star cat!'],
    hundred: ['一百颗！把整条银河画给你！', 'A hundred! I’ll draw you the galaxy!']
  }
}

// Keep the opening pair together. Shuffle subsequent responses without
// repeating a line at the boundary between two decks.
export function dialogue(script: Script) {
  function deck(lines: Line[], opening: number) {
    let queue = lines.slice(0, opening || lines.length)
    let last: Line | undefined
    return () => {
      if (!queue.length) {
        queue = lines.slice(opening)
        for (let i = queue.length - 1; i > 0; i--) {
          const j = Math.floor(Math.random() * (i + 1))
          const tmp = queue[j]
          queue[j] = queue[i]
          queue[i] = tmp
        }
        if (queue[0] === last) queue.push(queue.shift()!)
      }
      last = queue.shift()!
      return last
    }
  }
  return { tap: deck(script.taps, 2), triple: deck(script.triples, 0) }
}
