package internal

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	serializationCRC3D3 "github.com/MeidoPromotionAssociation/MeidoSerialization/v2/serialization/CRC3D3"
	"github.com/MeidoPromotionAssociation/MeidoSerialization/v2/serialization/KCES/aba"
	"github.com/MeidoPromotionAssociation/MeidoSerialization/v2/serialization/KCES/msgpack"
	CRC3D3Service "github.com/MeidoPromotionAssociation/MeidoSerialization/v2/service/CRC3D3"
)

// sampleNeimpTable 构造一张与游戏表格同形的 .neimp 值树：字符串键的映射，值是行数组
// 值树里同时放了字符串、无符号整数与 float32，覆盖 JSON 转换需要保留的几种类型
// sampleNeimpTable builds a .neimp value tree shaped like an in-game table: a map with string keys whose values are row arrays
// The tree carries strings, unsigned integers, and float32 so the JSON conversion has the kinds it must preserve
func sampleNeimpTable() serializationCRC3D3.Value {
	row := func(cells ...string) serializationCRC3D3.Value {
		values := make([]serializationCRC3D3.Value, 0, len(cells))
		for _, cell := range cells {
			values = append(values, serializationCRC3D3.Value{Kind: msgpack.KindString, Str: cell})
		}
		return serializationCRC3D3.Value{Kind: msgpack.KindArray, Array: values}
	}
	return serializationCRC3D3.Value{
		Kind: msgpack.KindMap,
		Map: []msgpack.MapEntry{
			{Key: serializationCRC3D3.Value{Kind: msgpack.KindString, Str: "version"}, Value: serializationCRC3D3.Value{Kind: msgpack.KindUint, Uint: 3}},
			{Key: serializationCRC3D3.Value{Kind: msgpack.KindString, Str: "scale"}, Value: serializationCRC3D3.Value{Kind: msgpack.KindFloat32, Float32: 1.5}},
			{
				Key: serializationCRC3D3.Value{Kind: msgpack.KindString, Str: "rows"},
				Value: serializationCRC3D3.Value{
					Kind: msgpack.KindArray,
					Array: []serializationCRC3D3.Value{
						row("name", "slot", "price"),
						row("maid_01", "1", "100"),
					},
				},
			},
		},
	}
}

// writeNeimpSample 把值树写成临时目录里的 .neimp 文件并返回其路径
// writeNeimpSample writes a value tree as a .neimp file in a temporary directory and returns its path
func writeNeimpSample(t *testing.T, name string, value serializationCRC3D3.Value) string {
	t.Helper()
	encoded, err := serializationCRC3D3.EncodeNeimp(value)
	if err != nil {
		t.Fatalf("encode the %s sample: %v", name, err)
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, encoded, 0644); err != nil {
		t.Fatalf("write the %s sample: %v", name, err)
	}
	return path
}

// TestNeimpTargets 检查 .neimp 只给出 JSON 目标，不会串到 .nei 的 CSV 目标上
// TestNeimpTargets checks .neimp offers the JSON target only and never leaks into the CSV target of .nei
func TestNeimpTargets(t *testing.T) {
	service := NewConvertService()

	targets := service.Targets(writeNeimpSample(t, "table.neimp", sampleNeimpTable()))
	if len(targets) != 1 || targets[0].Key != targetJson || targets[0].Ext != ".json" {
		t.Fatalf("Targets(.neimp) = %+v, want a single json target", targets)
	}

	// .nei 走 CSV，.neimp 走 JSON，两者只差一个字母但不能互相误判
	// .nei goes to CSV and .neimp goes to JSON, so a one-letter difference must not cross over
	neiTargets := service.Targets(filepath.Join(t.TempDir(), "table.nei"))
	if len(neiTargets) != 1 || neiTargets[0].Key != targetCsv {
		t.Errorf("Targets(.nei) = %+v, want a single csv target", neiTargets)
	}
}

// TestNeimpConvertToJson 检查 .neimp 转出的 JSON 落在 .neimp.json 上，且解析回来与原值树一致
// TestNeimpConvertToJson checks the JSON of a .neimp lands on .neimp.json and parses back into the original value tree
func TestNeimpConvertToJson(t *testing.T) {
	path := writeNeimpSample(t, "table.neimp", sampleNeimpTable())

	service := NewConvertService()
	outPath, err := service.Convert(context.Background(), path, targetJson, "")
	if err != nil {
		t.Fatalf("Convert(%q, json): %v", path, err)
	}
	// JSON 追加在原生扩展名之后，与 MeidoSerialization 的 .neimp.json 复合后缀一致
	// The JSON is appended after the native extension, matching MeidoSerialization's .neimp.json compound suffix
	if want := path + ".json"; outPath != want {
		t.Errorf("Convert output = %q, want %q", outPath, want)
	}

	written, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read the converted JSON: %v", err)
	}
	decoded, err := serializationCRC3D3.DecodeNeimpJSON(written)
	if err != nil {
		t.Fatalf("decode the converted JSON: %v", err)
	}
	// 解码会把映射键排序，所以比较基准取「原生文件自己解出来的值树」而不是手工构造的那份，
	// 两边再走同一个 JSON 编码器即可覆盖类型宽度与内容
	// Decoding sorts the map keys, so the baseline is the tree decoded from the native file rather than the
	// hand-built one, and running both sides through the same JSON encoder covers kinds, widths, and content
	native, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the native sample: %v", err)
	}
	baseline, err := serializationCRC3D3.DecodeNeimp(native)
	if err != nil {
		t.Fatalf("decode the native sample: %v", err)
	}
	wantJSON, err := serializationCRC3D3.EncodeNeimpJSON(baseline)
	if err != nil {
		t.Fatalf("encode the baseline as JSON: %v", err)
	}
	gotJSON, err := serializationCRC3D3.EncodeNeimpJSON(decoded)
	if err != nil {
		t.Fatalf("re-encode the decoded JSON: %v", err)
	}
	if !bytes.Equal(wantJSON, gotJSON) {
		t.Errorf("round-tripped JSON = %s, want %s", gotJSON, wantJSON)
	}
}

// TestNeimpConvertBatch 检查批量转换按目标目录写出，并把 .neimp.json 的复合后缀拼完整
// TestNeimpConvertBatch checks a batch conversion writes into the target directory and keeps the .neimp.json compound suffix whole
func TestNeimpConvertBatch(t *testing.T) {
	path := writeNeimpSample(t, "table.neimp", sampleNeimpTable())
	outDir := t.TempDir()

	outcomes, err := NewConvertService().ConvertBatch(context.Background(), []string{path}, targetJson, outDir)
	if err != nil {
		t.Fatalf("ConvertBatch: %v", err)
	}
	if len(outcomes) != 1 {
		t.Fatalf("ConvertBatch returned %d outcomes, want 1", len(outcomes))
	}
	if outcomes[0].Error != "" {
		t.Fatalf("ConvertBatch(%q) failed: %s", path, outcomes[0].Error)
	}
	want := filepath.Join(outDir, "table.neimp.json")
	if outcomes[0].OutputPath != want {
		t.Errorf("ConvertBatch output = %q, want %q", outcomes[0].OutputPath, want)
	}
	if _, err := os.Stat(want); err != nil {
		t.Errorf("stat the batch output: %v", err)
	}
}

// TestNeimpJSONDetection 检查 .neimp.json 不会被当成原生 .neimp 输入
// TestNeimpJSONDetection checks .neimp.json is not taken for a native .neimp input
func TestNeimpJSONDetection(t *testing.T) {
	if CRC3D3Service.IsCRC3D3NeimpFile("table.neimp.json") {
		t.Error("IsCRC3D3NeimpFile(.neimp.json) = true, want false")
	}
	if !CRC3D3Service.IsCRC3D3NeimpJSONFile("table.neimp.json") {
		t.Error("IsCRC3D3NeimpJSONFile(.neimp.json) = false, want true")
	}
	if supportsJsonConversion("table.neimp.json") {
		t.Error("supportsJsonConversion(.neimp.json) = true, want false, a JSON form is not a conversion input")
	}
}

// TestStandaloneObjectDefaultOutputNames 检查 2.6.0 的 .<type>.mskces 复合后缀在默认输出命名里被整体剥掉
// 2.6.0 起独立对象改名为 <name>.<type>.mskces，转换产物应当落在 <name>.png / <name>.glb / <name>.<audio> 上，
// 而不是把 .<type> 留在文件名里；JSON 仍按约定追加在完整原生文件名之后
// TestStandaloneObjectDefaultOutputNames checks the .<type>.mskces compound suffix from 2.6.0 is stripped whole in default output names
// Since 2.6.0 standalone objects are named <name>.<type>.mskces, so media outputs must land on <name>.png / <name>.glb / <name>.<audio>
// rather than keeping .<type> in the file name, while JSON still appends after the complete native file name
func TestStandaloneObjectDefaultOutputNames(t *testing.T) {
	object, err := aba.NewNativeTexture2DObject("sample", 1, 1, []byte{255, 0, 0, 255})
	if err != nil {
		t.Fatalf("build a sample Texture2D object: %v", err)
	}
	encoded, err := aba.EncodeNativeUnityObject(object)
	if err != nil {
		t.Fatalf("encode the sample Texture2D object: %v", err)
	}
	textureDir := filepath.Join(t.TempDir(), "Texture2D")
	if err := os.MkdirAll(textureDir, 0755); err != nil {
		t.Fatalf("create the Texture2D directory: %v", err)
	}
	input := filepath.Join(textureDir, "sample.texture2d.mskces")
	if err := os.WriteFile(input, encoded, 0644); err != nil {
		t.Fatalf("write the sample Texture2D object: %v", err)
	}

	service := NewConvertService()
	keys := make(map[string]bool)
	for _, target := range service.Targets(input) {
		keys[target.Key] = true
	}
	if !keys[targetPng] || !keys[targetJson] {
		t.Fatalf("Targets(%q) = %v, want png and json", input, keys)
	}

	ctx := context.Background()
	written, err := service.Convert(ctx, input, targetPng, "")
	if err != nil {
		t.Fatalf("Convert(%q, png): %v", input, err)
	}
	if want := filepath.Join(textureDir, "sample.png"); written != want {
		t.Errorf("default png output = %q, want %q", written, want)
	}
	if info, err := os.Stat(written); err != nil || info.Size() == 0 {
		t.Fatalf("png output %q is missing or empty: %v", written, err)
	}

	jsonPath, err := service.Convert(ctx, input, targetJson, "")
	if err != nil {
		t.Fatalf("Convert(%q, json): %v", input, err)
	}
	if want := input + ".json"; jsonPath != want {
		t.Errorf("default json output = %q, want %q", jsonPath, want)
	}
	if info, err := os.Stat(jsonPath); err != nil || info.Size() == 0 {
		t.Fatalf("json output %q is missing or empty: %v", jsonPath, err)
	}
}

// TestBatchOutputPathStripsStandaloneSuffix 检查批量转换的输出基名对 .mskces 复合后缀的处理
// TestBatchOutputPathStripsStandaloneSuffix checks batch output stems strip the .mskces compound suffix
func TestBatchOutputPathStripsStandaloneSuffix(t *testing.T) {
	outDir := t.TempDir()
	cases := []struct {
		input  string
		target string
		want   string
	}{
		{filepath.Join("Texture2D", "sample.texture2d.mskces"), targetPng, "sample.png"},
		{filepath.Join("Sprite", "icon.tex"), targetPng, "icon.png"},
		{filepath.Join("Mesh", "body.mmesh"), targetGlb, "body.glb"},
		{filepath.Join("AudioClip", "voice.audioclip.mskces"), targetAudio, "voice"},
		{filepath.Join("TextAsset", "table.nei"), targetCsv, "table.csv"},
		{filepath.Join("Material", "body.material.mskces"), targetJson, "body.material.mskces.json"},
	}
	for _, testCase := range cases {
		got := filepath.Base(batchOutputPath(outDir, testCase.input, testCase.target))
		if got != testCase.want {
			t.Errorf("batchOutputPath(%q, %q) = %q, want %q", testCase.input, testCase.target, got, testCase.want)
		}
	}
}

// TestCom3D2TexIsReportedUnsupported 检查 CM3D2_TEX 魔数的 .tex 被明确标为不支持
// 它与 KCES 原生 Texture2D/Sprite 共用 .tex 后缀，按魔数区分后前端才能给出准确提示而不是笼统的无转换目标
// TestCom3D2TexIsReportedUnsupported checks a .tex with the CM3D2_TEX magic is reported as unsupported
// It shares the .tex suffix with KCES native Texture2D/Sprite, and detecting it by magic lets the frontend show an accurate hint instead of a generic no-target message
func TestCom3D2TexIsReportedUnsupported(t *testing.T) {
	// CM3D2_TEX 按 .NET 字符串存储：1 字节长度前缀 + ASCII 签名
	// CM3D2_TEX is stored as a .NET string: a one-byte length prefix followed by the ASCII signature
	com3d2Tex := filepath.Join(t.TempDir(), "body.tex")
	if err := os.WriteFile(com3d2Tex, append([]byte{9}, []byte("CM3D2_TEX")...), 0644); err != nil {
		t.Fatalf("write the COM3D2 TEX sample: %v", err)
	}

	service := NewConvertService()
	if hint := service.UnsupportedHint(com3d2Tex); hint != UnsupportedHintCom3D2Tex {
		t.Errorf("UnsupportedHint(COM3D2 TEX) = %q, want %q", hint, UnsupportedHintCom3D2Tex)
	}
	if targets := service.Targets(com3d2Tex); len(targets) != 0 {
		t.Errorf("Targets(COM3D2 TEX) = %+v, want none", targets)
	}
	if _, err := service.Convert(context.Background(), com3d2Tex, targetPng, ""); err == nil || !strings.Contains(err.Error(), "COM3D2 TEX") {
		t.Errorf("Convert(COM3D2 TEX) error = %v, want a COM3D2 TEX unsupported error", err)
	}

	object, err := aba.NewNativeTexture2DObject("sample", 1, 1, []byte{255, 0, 0, 255})
	if err != nil {
		t.Fatalf("build a sample Texture2D object: %v", err)
	}
	encoded, err := aba.EncodeNativeUnityObject(object)
	if err != nil {
		t.Fatalf("encode the sample Texture2D object: %v", err)
	}
	nativeTex := filepath.Join(t.TempDir(), "sample.tex")
	if err := os.WriteFile(nativeTex, encoded, 0644); err != nil {
		t.Fatalf("write the KCES native Texture2D sample: %v", err)
	}
	if hint := service.UnsupportedHint(nativeTex); hint != "" {
		t.Errorf("UnsupportedHint(KCES native .tex) = %q, want empty", hint)
	}
}
