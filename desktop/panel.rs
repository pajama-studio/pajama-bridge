//! Pajama Bridge desktop UI, shared by AppKit and Win32.
//! A 600×544 logical canvas. The OS adapter maps each node to an accessible
//! control, supplies dynamic content by ID and owns the native event loop.
//! Layout, labels, section hierarchy, colors and routes are defined here.
pub type Emit = extern "C" fn(i32, i32, i32, i32, i32, i32, u32, u32, *const u16);
struct Theme {
    canvas: u32,
    card: u32,
    ink: u32,
    dim: u32,
    soft: u32,
    accent: u32,
    inset: u32,
}
impl Theme {
    fn new(dark: bool) -> Self {
        if dark {
            Self {
                canvas: 0x19191e,
                card: 0x25252d,
                ink: 0xf7f7fc,
                dim: 0xbab9c9,
                soft: 0x393048,
                accent: 0xd3b6ff,
                inset: 0x303039,
            }
        } else {
            Self {
                canvas: 0xf5f6fa,
                card: 0xffffff,
                ink: 0x121212,
                dim: 0x616273,
                soft: 0xeee7fb,
                accent: 0x6f3db4,
                inset: 0xf2f3f8,
            }
        }
    }
}
// The callback consumes a UTF-16 label immediately. No string crosses the
// language boundary with ownership attached.
#[unsafe(no_mangle)]
pub extern "C" fn pb_draw(flags: i32, page: i32, unread: i32, count: i32, file: i32, emit: Emit) {
    let paired = flags & 1 != 0;
    let paused = flags & 2 != 0;
    let mac = flags & 4 != 0;
    let admin = flags & 8 != 0;
    let muted = flags & 16 != 0;
    let online = flags & 64 != 0;
    let t = Theme::new(flags & 32 != 0);
    let n = |id, kind, x, y, w, h, fg, bg, label: &str| {
        let units: Vec<u16> = label.encode_utf16().chain([0]).collect();
        emit(id, kind, x, y, w, h, fg, bg, units.as_ptr());
    };
    let title = |text: &str| n(0, 2, 42, 103, 360, 36, t.ink, t.card, text);
    let action = |id, x, y, w, label: &str| n(id, 4, x, y, w, 40, 0xffffff, 0x6f3db4, label);
    let btn = |id, x, y, w, label: &str| n(id, 3, x, y, w, 36, t.accent, t.soft, label);
    let small = |id, x, y, w, label: &str| n(id, 3, x, y, w, 32, t.dim, t.inset, label);
    n(-1, 0, 0, 0, 600, 544, 0, t.canvas, "");
    n(0, 5, 24, 18, 38, 38, 0, t.canvas, "");
    n(0, 12, 74, 17, 248, 38, t.ink, t.canvas, "Pajama Bridge");
    n(0, 0, 454, 20, 124, 32, 0, t.card, "");
    n(
        0,
        0,
        471,
        31,
        10,
        10,
        0,
        if online && !paused {
            0xc4db22
        } else {
            0x8e58db
        },
        "",
    );
    n(
        0,
        1,
        490,
        20,
        85,
        32,
        t.ink,
        t.card,
        if !paired {
            "尚未连接"
        } else if paused {
            "已断开"
        } else if online {
            "已连接"
        } else {
            "连接中"
        },
    );
    n(0, 0, 22, 74, 556, 398, 0, t.card, "");
    let current = if !paired {
        if page == 7 && mac { 7 } else { 0 }
    } else if paused {
        2
    } else if page == 0 || page == 2 || page == 7 {
        1
    } else {
        page
    };
    match current {
        0 => {
            n(0, 5, 52, 113, 76, 76, 0, t.card, "");
            n(0, 2, 150, 119, 374, 35, t.ink, t.card, "连接你的设备");
            n(
                0,
                1,
                150,
                159,
                397,
                24,
                t.dim,
                t.card,
                "同一局域网，一次配对即可持续收发。",
            );
            n(0, 1, 54, 220, 408, 24, t.ink, t.card, "一次性邀请");
            n(0, 0, 52, 253, 496, 48, 0, t.inset, "");
            n(
                102,
                6,
                66,
                264,
                468,
                26,
                t.ink,
                t.inset,
                "粘贴来自可信设备的完整邀请",
            );
            action(103, 52, 320, 496, "加入信箱");
            if mac {
                btn(130, 52, 379, 496, "在这台 Mac 创建信箱")
            } else {
                n(
                    0,
                    1,
                    54,
                    384,
                    488,
                    26,
                    t.dim,
                    t.card,
                    "请在 Mac 上打开「设备」并生成邀请。",
                )
            }
        }
        2 => {
            n(0, 5, 261, 139, 78, 78, 0, t.card, "");
            n(0, 2, 240, 244, 300, 35, t.ink, t.card, "已暂停连接");
            n(
                0,
                1,
                141,
                294,
                401,
                25,
                t.dim,
                t.card,
                "设备身份已保留，重新连接即可收取离线消息。",
            );
            action(103, 166, 357, 268, "重新连接");
        }
        3 => {
            title("写消息");
            small(120, 471, 103, 80, "返回");
            n(0, 1, 45, 159, 72, 32, t.dim, t.card, "发送给");
            n(104, 7, 120, 158, 428, 34, t.ink, t.inset, "");
            n(0, 0, 42, 211, 516, 169, 0, t.inset, "");
            n(106, 8, 55, 223, 488, 144, t.ink, t.inset, "输入消息…");
            btn(108, 42, 405, 142, "发送文件…");
            action(107, 398, 403, 160, "发送消息");
        }
        4 => {
            title("设备与连接");
            small(120, 471, 103, 80, "返回");
            n(101, 1, 43, 151, 506, 29, t.dim, t.card, "");
            n(115, 9, 43, 192, 508, 82, t.ink, t.inset, "");
            if admin {
                btn(131, 42, 292, 152, "生成邀请");
                btn(132, 205, 292, 138, "撤销设备")
            }
            btn(
                112,
                42,
                348,
                146,
                if muted {
                    "取消静音"
                } else {
                    "静音通知"
                },
            );
            btn(113, 201, 348, 146, "补发队列");
            btn(103, 360, 348, 188, "断开连接");
            if mac {
                small(133, 42, 408, 153, "通知权限…")
            }
            small(114, 403, 408, 145, "退出应用");
        }
        5 => {
            title("邀请新设备");
            small(120, 471, 103, 80, "返回");
            n(
                0,
                1,
                44,
                153,
                500,
                28,
                t.dim,
                t.card,
                "设备名以小写字母开头。邀请在十分钟内有效，仅可用一次。",
            );
            n(0, 0, 42, 200, 331, 44, 0, t.inset, "");
            n(
                134,
                6,
                55,
                209,
                300,
                26,
                t.ink,
                t.inset,
                "例如 win 或 win-agent",
            );
            action(135, 389, 202, 165, "生成邀请");
            n(136, 9, 43, 271, 506, 97, t.ink, t.inset, "");
            btn(137, 390, 395, 160, "复制邀请");
        }
        6 => {
            title("消息详情");
            small(120, 471, 103, 80, "收件箱");
            n(138, 1, 44, 152, 504, 30, t.accent, t.card, "");
            n(139, 9, 43, 195, 510, 183, t.ink, t.inset, "");
            if file != 0 {
                btn(110, 43, 403, 159, "保存附件")
            }
            action(140, 396, 401, 157, "回复");
        }
        7 => {
            title("在 Mac 创建信箱");
            small(120, 471, 103, 80, "返回");
            n(
                0,
                1,
                43,
                167,
                506,
                30,
                t.dim,
                t.card,
                "选择当前可信局域网地址。只在这个地址监听端口 47821。",
            );
            n(141, 7, 43, 223, 510, 34, t.ink, t.inset, "");
            n(
                0,
                1,
                43,
                281,
                500,
                30,
                t.dim,
                t.card,
                "建议在路由器保留地址。不会修改防火墙或设置登录启动。",
            );
            action(142, 43, 389, 510, "确认并启动");
        }
        _ => {
            title("消息");
            if unread > 0 {
                n(
                    0,
                    1,
                    110,
                    105,
                    184,
                    30,
                    t.accent,
                    t.card,
                    &format!("{} 条未读", unread),
                )
            }
            action(121, 410, 96, 143, "＋  写消息");
            if count == 0 {
                n(0, 5, 268, 190, 64, 64, 0, t.card, "");
                n(0, 12, 245, 272, 228, 36, t.ink, t.card, "还没有消息");
                n(
                    0,
                    1,
                    155,
                    318,
                    367,
                    26,
                    t.dim,
                    t.card,
                    "从「设备」检查配对，或发送第一条消息。",
                );
            } else {
                // One native scrolling list. Both adapters virtualize the rows.
                n(105, 10, 42, 151, 516, 252, t.ink, t.inset, "消息历史");
                if count > 4 {
                    small(123, 42, 421, 104, "回到最新");
                    n(
                        0,
                        1,
                        161,
                        421,
                        235,
                        32,
                        t.dim,
                        t.card,
                        "向下滚动查看更早消息",
                    );
                }
            }
            small(117, 421, 421, 136, "刷新并标已读");
        }
    }
    n(116, 1, 26, 480, 548, 24, t.dim, t.canvas, "");
    if paired && !paused {
        small(122, 22, 505, 98, "设备");
        small(111, 132, 505, 136, "收件文件夹");
        n(
            0,
            1,
            379,
            504,
            198,
            32,
            t.dim,
            t.canvas,
            "文件保存在本机，手动接收",
        );
    } else {
        small(114, 22, 505, 92, "退出");
        n(0, 1, 398, 504, 179, 32, t.dim, t.canvas, "仅限可信局域网");
    }
}
#[unsafe(no_mangle)]
pub extern "C" fn pb_route(current: i32, id: i32) -> i32 {
    match id {
        120 => 1,
        121 | 140 => 3,
        122 => 4,
        130 => 7,
        131 => 5,
        105 => 6,
        _ => current,
    }
}
#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn routes() {
        assert_eq!(pb_route(1, 105), 6);
        assert_eq!(pb_route(6, 140), 3);
        assert_eq!(pb_route(3, 120), 1)
    }
}
