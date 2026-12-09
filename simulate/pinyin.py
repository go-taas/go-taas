#!/usr/bin/env python3
"""Pinyin mapping for the surnames/given names used in the company manifest."""

# Common surname pinyin subset (from company.py)
SURNAME_PINYIN = {
    "陈": "chen", "林": "lin", "吴": "wu", "赵": "zhao", "孙": "sun", "周": "zhou",
    "郑": "zheng", "黄": "huang", "许": "xu", "何": "he", "郭": "guo", "冯": "feng",
    "刘": "liu", "李": "li", "王": "wang", "张": "zhang", "杨": "yang", "宋": "song",
    "罗": "luo", "韩": "han", "唐": "tang", "谢": "xie", "曾": "zeng",
    "马": "ma", "徐": "xu", "高": "gao", "叶": "ye", "江": "jiang", "杜": "du",
    "蒋": "jiang", "胡": "hu", "沈": "shen", "苏": "su", "卢": "lu",
    "汤": "tang", "朱": "zhu", "秦": "qin", "贾": "jia", "彭": "peng", "龚": "gong",
    "凌": "ling", "魏": "wei", "戴": "dai", "范": "fan", "方": "fang", "石": "shi",
    "钟": "zhong", "董": "dong", "程": "cheng", "蔡": "cai", "任": "ren", "袁": "yuan",
    "邓": "deng", "曹": "cao", "陆": "lu", "孟": "meng", "严": "yan", "金": "jin",
    "柳": "liu", "史": "shi", "毛": "mao", "邱": "qiu", "黎": "li", "白": "bai",
    "狄": "di", "蓝": "lan", "万": "wan", "吕": "lv", "雷": "lei", "聂": "nie",
    "时": "shi", "邹": "zou", "欧阳": "ouyang", "慕容": "murong", "上官": "shangguan",
    "司徒": "situ", "诸葛": "zhuge", "皇甫": "huangfu", "司马": "sima", "公孙": "gongsun",
    "独孤": "dugu", "尹": "yin", "陶": "tao", "崔": "cui", "庞": "pang", "焦": "jiao",
    "元": "yuan", "康": "kang", "宗": "zong", "戚": "qi", "尤": "you", "蓝": "lan",
    "夏": "xia", "顾": "gu", "候": "hou", "苗": "miao", "倪": "ni", "霍": "huo",
}

# Given-name character pinyin
GIVEN_PINYIN = {
    "志": "zhi", "远": "yuan", "睿": "rui", "明": "ming", "轩": "xuan", "天": "tian",
    "宇": "yu", "浩": "hao", "涵": "han", "泽": "ze", "文": "wen", "豪": "hao",
    "俊": "jun", "杰": "jie", "思": "si", "昂": "ang", "建": "jian", "博": "bo",
    "辉": "hui", "晨": "chen", "曦": "xi", "嘉": "jia", "一": "yi", "鸣": "ming",
    "尚": "shang", "儒": "ru", "子": "zi", "墨": "mo", "瑞": "rui", "立": "li",
    "群": "qun", "启": "qi", "航": "hang", "熙": "xi", "凯": "kai", "卓": "zhuo",
    "然": "ran", "昊": "hao", "擎": "qing", "凡": "fan", "楠": "nan", "星": "xing",
    "清": "qing", "伟": "wei", "振": "zhen", "桐": "tong", "雨": "yu", "欣": "xin",
    "妍": "yan", "乐": "le", "晓": "xiao", "峰": "feng", "望": "wang", "舒": "shu",
    "华": "hua", "雪": "xue", "宇": "yu", "中": "zhong", "同": "tong",
    "云": "yun", "玉": "yu", "枫": "feng", "桥": "qiao", "明": "ming", "辉": "hui",
    "慧": "hui", "梅": "mei", "阳": "yang", "宁": "ning", "政": "zheng", "华": "hua",
    "宏": "hong", "伟": "wei", "光": "guang", "长": "chang", "生": "sheng", "清": "qing",
    "源": "yuan", "正": "zheng", "峰": "feng", "康": "kang", "达": "da", "安": "an",
    "成": "cheng", "立": "li", "文": "wen", "臣": "chen", "卫": "wei", "虎": "hu",
    "飞": "fei", "强": "qiang", "军": "jun", "平": "ping", "斌": "bin",
    "磊": "lei", "超": "chao", "鹏": "peng", "涛": "tao", "洋": "yang",
    "凡": "fan", "静": "jing", "丽": "li", "娟": "juan", "爽": "shuang",
    "晴": "qing", "云": "yun", "若": "ruo", "谷": "gu", "聪": "cong",
    "念": "nian", "羽": "yu", "雪": "xue", "伟": "wei", "清": "qing",
    "振": "zhen", "泽": "ze", "梓": "zi", "宸": "chen", "涵": "han",
    "雨": "yu", "轩": "xuan", "博": "bo", "文": "wen", "杰": "jie",
    "昊": "hao", "铭": "ming", "峰": "feng", "辉": "hui", "涛": "tao",
    "洋": "yang", "鑫": "xin", "磊": "lei", "鹏": "peng", "翔": "xiang",
    "宇": "yu", "阳": "yang", "朗": "lang", "青": "qing", "辰": "chen",
    "亮": "liang", "广": "guang", "景": "jing", "楷": "kai", "欢": "huan",
    "维": "wei", "行": "xing", "齐": "qi",
}


def pinyin_name(surname, given):
    s = SURNAME_PINYIN.get(surname) or "x"
    g = ""
    for ch in given:
        g += GIVEN_PINYIN.get(ch, "x")
    return s + g


def username_for(surname, given):
    return pinyin_name(surname, given)