// Package resolution 统一按「有效分辨率」判定画质档位。
//
// 只按高度分档会把 3840×1600（2.40:1 超宽 4K）、3440×1440（21:9）等
// 超宽屏视频误判成低一档。对宽高比超过 16:9 的片源，改按像素总量就近
// 归入标准档位；标准与窄画幅仍按高度判定，保持既有行为不变。
package resolution

import "fmt"

// 相邻标准 16:9 档位像素数的几何平均，作为像素量分档边界。
// 2560×1080 (2.37:1 超宽 1080p) 的像素数恰好等于 tier1440，
// 因此 1440 档用严格大于，避免把它误升成 1440p。
const (
	tier4320 int64 = 16588800 // sqrt(7680×4320 × 3840×2160)
	tier2160 int64 = 5529600  // sqrt(3840×2160 × 2560×1440)
	tier1440 int64 = 2764800  // sqrt(2560×1440 × 1920×1080)
	tier1080 int64 = 1382400  // sqrt(1920×1080 × 1280×720)
	tier720  int64 = 614400   // sqrt(1280×720 × 854×480)
)

// EffectiveHeight 返回用于画质分档的等效高度（标准档高：4320/2160/1440/1080/720/480）。
// 标准或窄画幅直接返回真实高度；超宽屏按像素量归到对应标准档高；
// 宽高缺失时按已知维度折算，两者皆无返回 0。
func EffectiveHeight(width, height int) int {
	if width <= 0 && height <= 0 {
		return 0
	}
	if width <= 0 {
		return height
	}
	if height <= 0 {
		return width * 9 / 16
	}
	if width*9 <= height*16 {
		return height
	}
	pixels := int64(width) * int64(height)
	switch {
	case pixels >= tier4320:
		return 4320
	case pixels >= tier2160:
		return 2160
	case pixels > tier1440:
		return 1440
	case pixels >= tier1080:
		return 1080
	case pixels >= tier720:
		return 720
	default:
		return 480
	}
}

// Label 返回展示用分辨率标签，如 "2160p"、"1440p"、"1080p"、"720p"、"576p"。
func Label(width, height int) string {
	eff := EffectiveHeight(width, height)
	if eff <= 0 {
		return ""
	}
	switch {
	case eff >= 3500:
		return "4320p"
	case eff >= 2000:
		return "2160p"
	case eff >= 1400:
		return "1440p"
	case eff >= 1000:
		return "1080p"
	case eff >= 700:
		return "720p"
	default:
		return fmt.Sprintf("%dp", eff)
	}
}

// Score 返回画质档位分（越大越好），未知分辨率返回 0。
func Score(width, height int) int {
	switch eff := EffectiveHeight(width, height); {
	case eff >= 3500:
		return 6
	case eff >= 2000:
		return 5
	case eff >= 1400:
		return 4
	case eff >= 1000:
		return 3
	case eff >= 700:
		return 2
	case eff > 0:
		return 1
	default:
		return 0
	}
}
