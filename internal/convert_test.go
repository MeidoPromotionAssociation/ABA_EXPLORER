package internal

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	serializationCRC3D3 "github.com/MeidoPromotionAssociation/MeidoSerialization/v2/serialization/CRC3D3"
	serializationKCES "github.com/MeidoPromotionAssociation/MeidoSerialization/v2/serialization/KCES"
	"github.com/MeidoPromotionAssociation/MeidoSerialization/v2/serialization/KCES/aba"
	"github.com/MeidoPromotionAssociation/MeidoSerialization/v2/serialization/KCES/msgpack"
	CRC3D3Service "github.com/MeidoPromotionAssociation/MeidoSerialization/v2/service/CRC3D3"
	KCESService "github.com/MeidoPromotionAssociation/MeidoSerialization/v2/service/KCES"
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

// writeGltfSample 先写出最小合法 .model 与 .mmesh，再经 ModelService 导出为 .glb 或 .gltf 测试样本
// writeGltfSample writes a minimal valid .model and .mmesh pair and exports it through ModelService as a .glb or .gltf sample
func writeGltfSample(t *testing.T, dir string, stem string, format string) string {
	t.Helper()
	sourceDir := t.TempDir()
	fileName := stem + ".model"
	meshFileName := stem + ".mmesh"
	modelName := stem + "_root"
	materialName := stem + "_mat"

	model := serializationKCES.NewModel()
	model.FileName = &fileName
	model.MeshFileName = &meshFileName
	model.ModelName = &modelName
	model.TransData = []*serializationKCES.TransData{
		{
			Name:     &modelName,
			ParentNo: -1,
			Rot:      serializationKCES.Vector4{W: 1},
			Scale:    serializationKCES.Vector3{X: 1, Y: 1, Z: 1},
		},
	}
	model.BoneNames = []*string{&modelName}
	model.MaterialFileName = []*string{&materialName}

	geometry := &aba.MeshGeometry{
		Name:        modelName,
		Positions:   [][3]float32{{0, 0, 0}, {1, 0, 0}, {0, 1, 0}},
		Normals:     [][3]float32{{0, 0, 1}, {0, 0, 1}, {0, 0, 1}},
		SkinCounts:  []uint8{1, 1, 1},
		SkinIndices: []uint32{0, 0, 0},
		SkinWeights: []float32{1, 1, 1},
		BindPoses:   [][16]float32{{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}},
		Primitives:  []aba.MeshPrimitive{{Mode: aba.MeshPrimitiveModeTriangles, Indices: []uint32{0, 1, 2}}},
	}

	meshObject, err := aba.NewNativeMeshObject(meshFileName, geometry)
	if err != nil {
		t.Fatalf("build native mesh sample: %v", err)
	}
	meshBytes, err := aba.WriteMMesh(meshObject)
	if err != nil {
		t.Fatalf("encode native mesh sample: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir, meshFileName), meshBytes, 0644); err != nil {
		t.Fatalf("write native mesh sample: %v", err)
	}
	modelBytes, err := serializationKCES.EncodeModel(model)
	if err != nil {
		t.Fatalf("encode model sample: %v", err)
	}
	modelPath := filepath.Join(sourceDir, fileName)
	if err := os.WriteFile(modelPath, modelBytes, 0644); err != nil {
		t.Fatalf("write model sample: %v", err)
	}

	outPath := filepath.Join(dir, stem+"."+format)
	if err := (&KCESService.ModelService{}).ConvertModelToGLTF(context.Background(), modelPath, outPath, format, maxConvertOutputBytes); err != nil {
		t.Fatalf("export %s sample: %v", format, err)
	}
	return outPath
}

// assertValidModelAndMesh 验证输出目录里的 .model 与 .mmesh 都能解码且关键信息完整
// assertValidModelAndMesh checks both .model and .mmesh in outputDir decode cleanly with the expected fields
func assertValidModelAndMesh(t *testing.T, outputDir string, stem string) {
	t.Helper()
	modelPath := filepath.Join(outputDir, stem+".model")
	meshPath := filepath.Join(outputDir, stem+".mmesh")

	modelData, err := os.ReadFile(modelPath)
	if err != nil {
		t.Fatalf("read converted model %q: %v", modelPath, err)
	}
	model, err := serializationKCES.DecodeModel(modelData)
	if err != nil {
		t.Fatalf("decode converted model %q: %v", modelPath, err)
	}
	if model.FileName == nil || *model.FileName != stem+".model" {
		t.Errorf("model.FileName = %v, want %q", model.FileName, stem+".model")
	}
	if model.MeshFileName == nil || *model.MeshFileName != stem+".mmesh" {
		t.Errorf("model.MeshFileName = %v, want %q", model.MeshFileName, stem+".mmesh")
	}
	if model.ModelName == nil || *model.ModelName != stem+"_root" {
		t.Errorf("model.ModelName = %v, want %q", model.ModelName, stem+"_root")
	}
	if len(model.MaterialFileName) != 1 || *model.MaterialFileName[0] != stem+"_mat" {
		t.Errorf("model.MaterialFileName = %+v, want [%q]", model.MaterialFileName, stem+"_mat")
	}

	meshData, err := os.ReadFile(meshPath)
	if err != nil {
		t.Fatalf("read converted mesh %q: %v", meshPath, err)
	}
	meshObject, err := aba.ReadMMesh(meshData)
	if err != nil {
		t.Fatalf("read native mesh %q: %v", meshPath, err)
	}
	geometry, err := meshObject.DecodeMeshGeometry()
	if err != nil {
		t.Fatalf("decode native mesh %q: %v", meshPath, err)
	}
	if len(geometry.Positions) != 3 {
		t.Errorf("mesh vertex count = %d, want 3", len(geometry.Positions))
	}
	if len(geometry.Primitives) != 1 || len(geometry.Primitives[0].Indices) != 3 {
		t.Errorf("mesh primitives = %+v, want 1 triangle", geometry.Primitives)
	}
}

// TestGltfTargets 检查 .glb 与 .gltf 只给出 model 目标，不会串到 glb 或 json 目标
// TestGltfTargets checks .glb and .gltf offer the model target only and never leak into glb or json
func TestGltfTargets(t *testing.T) {
	service := NewConvertService()
	dir := t.TempDir()

	for _, name := range []string{"dress.glb", "dress.gltf", "DRESS.GLB", "DRESS.GLTF"} {
		targets := service.Targets(filepath.Join(dir, name))
		if len(targets) != 1 || targets[0].Key != targetModel || targets[0].Ext != "" {
			t.Errorf("Targets(%q) = %+v, want a single model target", name, targets)
		}
	}
}

// TestGltfConvertToModel 检查 .glb 与 .gltf 都能转换回 .model 与 .mmesh，覆盖默认同目录与指定输出目录两种方式
// TestGltfConvertToModel checks both .glb and .gltf convert back into .model and .mmesh both next to the input and in an explicit output directory
func TestGltfConvertToModel(t *testing.T) {
	service := NewConvertService()

	for _, format := range []string{"glb", "gltf"} {
		t.Run(format+"_default_dir", func(t *testing.T) {
			workDir := t.TempDir()
			stem := "sample_" + format
			inputPath := writeGltfSample(t, workDir, stem, format)

			written, err := service.Convert(context.Background(), inputPath, targetModel, "")
			if err != nil {
				t.Fatalf("Convert(%q, model, \"\"): %v", inputPath, err)
			}
			if written != workDir {
				t.Errorf("Convert output = %q, want %q", written, workDir)
			}
			assertValidModelAndMesh(t, workDir, stem)
		})

		t.Run(format+"_custom_dir", func(t *testing.T) {
			inputDir := t.TempDir()
			outDir := filepath.Join(t.TempDir(), "out")
			stem := "custom_" + format
			inputPath := writeGltfSample(t, inputDir, stem, format)

			written, err := service.Convert(context.Background(), inputPath, targetModel, outDir)
			if err != nil {
				t.Fatalf("Convert(%q, model, %q): %v", inputPath, outDir, err)
			}
			if written != outDir {
				t.Errorf("Convert output = %q, want %q", written, outDir)
			}
			assertValidModelAndMesh(t, outDir, stem)
		})
	}
}

// TestGltfConvertBatch 检查批量把 .glb 与 .gltf 转换回 .model 与 .mmesh 到同一输出目录，且混入非 glTF 文件不会中断其余文件
// TestGltfConvertBatch checks batch conversion of .glb and .gltf into one output directory and keeps going when a non-glTF file is mixed in
func TestGltfConvertBatch(t *testing.T) {
	inputDir := t.TempDir()
	glbPath := writeGltfSample(t, inputDir, "outfit_a", "glb")
	gltfPath := writeGltfSample(t, inputDir, "outfit_b", "gltf")
	otherPath := filepath.Join(inputDir, "ignore.nei")
	if err := os.WriteFile(otherPath, []byte("not gltf"), 0644); err != nil {
		t.Fatalf("write non-gltf file: %v", err)
	}
	outDir := t.TempDir()

	outcomes, err := NewConvertService().ConvertBatch(context.Background(), []string{glbPath, otherPath, gltfPath}, targetModel, outDir)
	if err != nil {
		t.Fatalf("ConvertBatch: %v", err)
	}
	if len(outcomes) != 3 {
		t.Fatalf("ConvertBatch returned %d outcomes, want 3", len(outcomes))
	}
	if outcomes[0].Error != "" || outcomes[0].OutputPath != outDir {
		t.Errorf("outcome[0] (.glb) = %+v, want output %q without error", outcomes[0], outDir)
	}
	if outcomes[1].Error == "" || outcomes[1].OutputPath != "" {
		t.Errorf("outcome[1] (.nei) = %+v, want an error", outcomes[1])
	}
	if outcomes[2].Error != "" || outcomes[2].OutputPath != outDir {
		t.Errorf("outcome[2] (.gltf) = %+v, want output %q without error", outcomes[2], outDir)
	}
	assertValidModelAndMesh(t, outDir, "outfit_a")
	assertValidModelAndMesh(t, outDir, "outfit_b")
}
