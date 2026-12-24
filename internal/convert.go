package internal

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	serializationCOM3D2 "github.com/MeidoPromotionAssociation/MeidoSerialization/v2/serialization/COM3D2"
	"github.com/MeidoPromotionAssociation/MeidoSerialization/v2/serialization/binaryio/stream"
	CRC3D3Service "github.com/MeidoPromotionAssociation/MeidoSerialization/v2/service/CRC3D3"
	KCESService "github.com/MeidoPromotionAssociation/MeidoSerialization/v2/service/KCES"
)

// maxConvertOutputBytes 是单次转换允许写出的最大字节数，与 MeidoSerialization 的默认上限一致
// maxConvertOutputBytes caps the bytes one conversion may write, matching MeidoSerialization's default limit
const maxConvertOutputBytes int64 = 10 << 30

// 转换目标键，前端按键选择目标格式并做 i18n / Conversion target keys the frontend selects by and localizes
// 3D 资源导出只保留 glb：glTF 的文本形态（.gltf 与外部 .bin）在多文件与贴图引用上更容易出问题，
// 二进制的 glb 是自包含单文件，前端把它显示为 glTF(glb)；
// 反向转换回 .model 与 .mmesh 时同时接受 .glb 与 .gltf，目标键为 model
// Only glb remains for 3D exports: the textual glTF form (a .gltf plus external .bin) is more error prone around multiple files and texture references,
// while binary glb is a self-contained single file, shown in the frontend as glTF(glb);
// converting back to .model and .mmesh accepts both .glb and .gltf under the model target key
const (
	targetJson  = "json"
	targetPng   = "png"
	targetGlb   = "glb"
	targetModel = "model"
	targetAudio = "audio"
	targetCsv   = "csv"
)

// 不支持转换的已知格式代码，前端按代码显示对应语言的提示
// Reason codes for known unsupported formats, which the frontend localizes
const (
	// UnsupportedHintCom3D2Tex 表示文件魔数为 CM3D2_TEX 的 COM3D2 TEX，本应用只处理 KCES 原生 Texture2D/Sprite
	// UnsupportedHintCom3D2Tex marks a COM3D2 TEX whose magic is CM3D2_TEX, since this app only handles KCES native Texture2D/Sprite
	UnsupportedHintCom3D2Tex = "com3d2_tex"
)

// ConvertService 把解包产物与 KCES 原生文件转换为通用格式，全部直接调用 MeidoSerialization 的 service 包
// ConvertService converts unpacked assets and KCES native files into common formats by calling MeidoSerialization's service packages directly
type ConvertService struct {
	media *KCESService.NativeUnityMediaService
	model *KCESService.ModelService
}

// NewConvertService 创建转换服务 / NewConvertService creates the conversion service
func NewConvertService() *ConvertService {
	return &ConvertService{
		media: &KCESService.NativeUnityMediaService{},
		model: &KCESService.ModelService{},
	}
}

// ConvertTarget 是一个文件可用的转换目标 / ConvertTarget is one available conversion target for a file
type ConvertTarget struct {
	Key string `json:"key"` // 目标键：json/png/glb/model/audio/csv / Target key: json/png/glb/model/audio/csv
	Ext string `json:"ext"` // 输出扩展名，audio 与 model 为空（audio 在转换时探测，model 输出目录内的 .model 与 .mmesh） / Output extension, empty for audio (detected at conversion time) and model (writes .model and .mmesh into a directory)
}

// ConvertOutcome 是一个文件的转换结果 / ConvertOutcome is the conversion result of one file
type ConvertOutcome struct {
	InputPath  string `json:"inputPath"`  // 输入路径 / Input path
	OutputPath string `json:"outputPath"` // 输出路径，失败时为空 / Output path, empty on failure
	Target     string `json:"target"`     // 使用的目标键 / Target key used
	Error      string `json:"error"`      // 失败原因，成功时为空 / Failure reason, empty on success
}

// Targets 返回一个文件可用的转换目标，同一文件可能同时支持结构化 JSON 与媒体导出
// Targets returns the conversion targets available for one file, which may support both structured JSON and a media export
func (s *ConvertService) Targets(path string) []ConvertTarget {
	targets := make([]ConvertTarget, 0, 3)
	if KCESService.IsKCESNativeTexture2DFile(path) || KCESService.IsKCESNativeSpriteFile(path) {
		targets = append(targets, ConvertTarget{Key: targetPng, Ext: ".png"})
	}
	if KCESService.IsKCESNativeMeshFile(path) || KCESService.IsKCESNativeAnimationClipFile(path) || KCESService.IsKCESModelFile(path) {
		targets = append(targets, ConvertTarget{Key: targetGlb, Ext: ".glb"})
	}
	if KCESService.IsKCESGLTFFile(path) {
		targets = append(targets, ConvertTarget{Key: targetModel})
	}
	if KCESService.IsKCESNativeAudioClipFile(path) {
		targets = append(targets, ConvertTarget{Key: targetAudio})
	}
	if KCESService.IsKCESNeiFile(path) {
		targets = append(targets, ConvertTarget{Key: targetCsv, Ext: ".csv"})
	}
	if supportsJsonConversion(path) {
		targets = append(targets, ConvertTarget{Key: targetJson, Ext: ".json"})
	}
	return targets
}

// UnsupportedHint 返回文件不支持转换的原因代码，空串表示没有已知的不支持原因
// COM3D2 TEX 与 KCES 原生对象都使用 .tex 后缀，按 CM3D2_TEX 魔数区分并给出明确提示
// UnsupportedHint returns a reason code when a file is a known unsupported format, or an empty string otherwise
// COM3D2 TEX and KCES native objects both use the .tex suffix, so the CM3D2_TEX magic distinguishes them and drives the hint
func (s *ConvertService) UnsupportedHint(path string) string {
	if isCOM3D2TexFile(path) {
		return UnsupportedHintCom3D2Tex
	}
	return ""
}

// isCOM3D2TexFile 判断文件头是否以 CM3D2_TEX 魔数开头
// 签名用库的 BinaryReader.ReadString 读取，与 serialization/COM3D2 读 .tex 的方式保持一致
// isCOM3D2TexFile reports whether the file starts with the CM3D2_TEX signature
// The signature is read with the library's BinaryReader.ReadString, matching how serialization/COM3D2 reads .tex files
func isCOM3D2TexFile(path string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	signature, err := stream.NewBinaryReader(file).ReadString()
	return err == nil && signature == serializationCOM3D2.TexSignature
}

// supportsJsonConversion 判断文件是否有对应的结构化 JSON 转换服务
// 判定集合与 MeidoSerialization CLI 的 convert2json 保持一致
// supportsJsonConversion reports whether a file has a structured JSON conversion service
// The set matches MeidoSerialization's convert2json CLI
func supportsJsonConversion(path string) bool {
	return CRC3D3Service.IsCRC3D3NeimpFile(path) ||
		KCESService.IsKCESBridgeSessionFile(path) ||
		KCESService.IsKCESGP03BridgeFile(path) ||
		KCESService.IsKCESExportNameMapFile(path) ||
		KCESService.IsKCESSavedAttachFile(path) ||
		KCESService.IsKCESSystemDataFile(path) ||
		KCESService.IsKCESPathsFile(path) ||
		KCESService.IsKCESMaidColliderFile(path) ||
		KCESService.IsKCESPayloadFile(path) ||
		KCESService.IsKCESPartsFile(path) ||
		KCESService.IsKCESMiscFile(path) ||
		KCESService.IsKCESRawUnityBytesFile(path) ||
		KCESService.IsKCESCtFile(path) ||
		KCESService.IsKCESPresetFile(path) ||
		KCESService.IsKCESPersetFile(path) ||
		KCESService.IsKCESPskFile(path) ||
		KCESService.IsKCESDataFile(path)
}

// convertToJson 按 MeidoSerialization CLI 的判定顺序分发到对应的结构化 JSON 转换服务
// .neimp 排在 COM3D2/KCES 之前，CLI 也是在探测旧格式之前先认领它；.perset 排在 .preset 之前，
// 因为 IsKCESPresetFile 同时匹配两种扩展名
// convertToJson dispatches to the matching structured JSON conversion service in MeidoSerialization's CLI order
// .neimp comes before COM3D2/KCES because the CLI claims it before probing the legacy formats, and .perset comes
// before .preset because IsKCESPresetFile matches both extensions
func (s *ConvertService) convertToJson(ctx context.Context, path string, outPath string) error {
	switch {
	case CRC3D3Service.IsCRC3D3NeimpFile(path):
		return (&CRC3D3Service.NeimpService{}).ConvertNeimpToJSON(ctx, path, outPath, maxConvertOutputBytes)
	case KCESService.IsKCESBridgeSessionFile(path):
		return (&KCESService.BridgeSessionService{}).ConvertBridgeSessionToJSON(ctx, path, outPath, maxConvertOutputBytes)
	case KCESService.IsKCESGP03BridgeFile(path):
		return (&KCESService.GP03BridgeService{}).ConvertBridgeToJSON(ctx, path, outPath, maxConvertOutputBytes)
	case KCESService.IsKCESExportNameMapFile(path):
		return (&KCESService.ExportNameMapService{}).ConvertExportNameMapToJSON(ctx, path, outPath, maxConvertOutputBytes)
	case KCESService.IsKCESSavedAttachFile(path):
		return (&KCESService.SavedAttachService{}).ConvertSavedAttachToJSON(ctx, path, outPath, maxConvertOutputBytes)
	case KCESService.IsKCESSystemDataFile(path):
		return (&KCESService.SystemDataService{}).ConvertSystemDataToJSON(ctx, path, outPath, maxConvertOutputBytes)
	case KCESService.IsKCESPathsFile(path):
		return (&KCESService.PathsService{}).ConvertPathsToJSON(ctx, path, outPath, maxConvertOutputBytes)
	case KCESService.IsKCESMaidColliderFile(path):
		return (&KCESService.MaidColliderService{}).ConvertMaidColliderToJSON(ctx, path, outPath, maxConvertOutputBytes)
	case KCESService.IsKCESPayloadFile(path):
		return (&KCESService.PayloadService{}).ConvertPayloadToJson(ctx, path, outPath, maxConvertOutputBytes)
	case KCESService.IsKCESPartsFile(path):
		return (&KCESService.PartsService{}).ConvertPartsToJson(ctx, path, outPath, maxConvertOutputBytes)
	case KCESService.IsKCESMiscFile(path):
		return (&KCESService.MiscService{}).ConvertMiscToJson(ctx, path, outPath, maxConvertOutputBytes)
	case KCESService.IsKCESRawUnityBytesFile(path):
		return (&KCESService.RawUnityObjectService{}).ConvertRawUnityObjectToJson(ctx, path, outPath, maxConvertOutputBytes)
	case KCESService.IsKCESCtFile(path):
		return (&KCESService.CtService{}).ConvertCtToJson(ctx, path, outPath, maxConvertOutputBytes)
	case KCESService.IsKCESPersetFile(path):
		return (&KCESService.PersetService{}).ConvertPersetToJson(ctx, path, outPath, maxConvertOutputBytes)
	case KCESService.IsKCESPresetFile(path):
		return (&KCESService.PresetService{}).ConvertPresetToJson(ctx, path, outPath, maxConvertOutputBytes)
	case KCESService.IsKCESDataFile(path):
		return (&KCESService.DataService{}).ConvertDataToJson(ctx, path, outPath, maxConvertOutputBytes)
	default:
		return fmt.Errorf("no structured JSON conversion for %s", filepath.Ext(path))
	}
}

// Convert 按目标键转换单个文件，outPath 为空时按目标的默认命名写到输入文件旁
// 对于 model 目标，outPath 表示输出目录（为空时写到输入文件所在目录），并返回该目录
// Convert converts one file for a target key and writes next to the input using the target's default naming when outPath is empty
// For the model target, outPath is the output directory (defaulting to the input file's directory) and that directory is returned
func (s *ConvertService) Convert(ctx context.Context, path string, target string, outPath string) (string, error) {
	outPath = strings.TrimSpace(outPath)
	// COM3D2 TEX 不支持任何目标，批量转换里也要给出明确原因而不是按目标逐个报解析失败
	// COM3D2 TEX supports no target, so batch conversions must report the real reason instead of a per-target parse failure
	if isCOM3D2TexFile(path) {
		return "", fmt.Errorf("COM3D2 TEX is not supported: %s", path)
	}
	switch target {
	case targetPng:
		if outPath == "" {
			outPath = KCESService.NativeUnityMediaBasePath(path) + ".png"
		}
		return outPath, s.convertToImage(ctx, path, outPath)
	case targetGlb:
		if outPath == "" {
			outPath = KCESService.NativeUnityMediaBasePath(path) + ".glb"
		}
		return outPath, s.convertToGltf(ctx, path, outPath)
	case targetModel:
		return s.convertFromGltf(ctx, path, outPath)
	case targetAudio:
		return s.convertAudio(ctx, path, outPath)
	case targetCsv:
		if outPath == "" {
			outPath = KCESService.NativeUnityMediaBasePath(path) + ".csv"
		}
		return outPath, (&KCESService.DataService{}).ConvertNeiToCSV(path, outPath)
	case targetJson:
		if outPath == "" {
			outPath = path + ".json"
		}
		return outPath, s.convertToJson(ctx, path, outPath)
	default:
		return "", fmt.Errorf("unsupported conversion target %q", target)
	}
}

// ConvertBatch 批量转换，单个文件失败不会中断其余文件，逐条返回结果
// outDir 为空时输出写到各输入文件旁
// ConvertBatch converts many files, records each result, and keeps going when one file fails
// An empty outDir writes each output next to its input file
func (s *ConvertService) ConvertBatch(ctx context.Context, paths []string, target string, outDir string) ([]ConvertOutcome, error) {
	outDir = strings.TrimSpace(outDir)
	if outDir != "" {
		if err := os.MkdirAll(outDir, 0755); err != nil {
			return nil, fmt.Errorf("create %q: %w", outDir, err)
		}
	}
	outcomes := make([]ConvertOutcome, 0, len(paths))
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return outcomes, err
		}
		outcome := ConvertOutcome{InputPath: path, Target: target}
		outPath := ""
		if outDir != "" {
			outPath = batchOutputPath(outDir, path, target)
		}
		written, err := s.Convert(ctx, path, target, outPath)
		if err != nil {
			outcome.Error = err.Error()
		} else {
			outcome.OutputPath = written
		}
		outcomes = append(outcomes, outcome)
	}
	return outcomes, nil
}

// batchOutputPath 为批量转换在输出目录内构造目标路径，JSON 追加扩展名而媒体格式替换扩展名
// 媒体基名走 NativeUnityMediaBasePath，2.6.0 起的 .<type>.mskces 复合后缀（如 voice.audioclip.mskces）会整体剥掉，
// 产出 voice.ogg 而不是 voice.audioclip.ogg；JSON 仍按约定追加在完整原生文件名之后
// batchOutputPath builds the destination inside the output directory for a batch conversion, appending the extension for JSON and replacing it for media formats
// The media stem goes through NativeUnityMediaBasePath so the .<type>.mskces compound suffix added in 2.6.0 (such as voice.audioclip.mskces)
// is stripped whole, yielding voice.ogg instead of voice.audioclip.ogg, while JSON still appends after the complete native file name
func batchOutputPath(outDir string, inputPath string, target string) string {
	if target == targetJson {
		return filepath.Join(outDir, filepath.Base(inputPath)+".json")
	}
	if target == targetModel {
		// glTF/GLB 转 Model 会同时写出 .model 与 .mmesh，输出位置是目标目录本身
		// Converting glTF/GLB to Model writes both .model and .mmesh, so the destination is the output directory itself
		return outDir
	}
	stem := filepath.Base(KCESService.NativeUnityMediaBasePath(inputPath))
	if target == targetAudio {
		// 音频扩展名要等探测结果，先给出无扩展名的基名，convertAudio 会补齐
		// The audio extension depends on detection, so the stem goes out bare and convertAudio completes it
		return filepath.Join(outDir, stem)
	}
	return filepath.Join(outDir, stem+"."+target)
}

// convertToImage 把原生 Texture2D 或 Sprite 导出为 PNG / convertToImage exports a native Texture2D or Sprite to PNG
func (s *ConvertService) convertToImage(ctx context.Context, path string, outPath string) error {
	switch {
	case KCESService.IsKCESNativeSpriteFile(path):
		return s.media.ConvertSpriteToPNG(ctx, path, outPath, maxConvertOutputBytes)
	case KCESService.IsKCESNativeTexture2DFile(path):
		return s.media.ConvertTexture2DToImage(ctx, path, outPath, "png", maxConvertOutputBytes)
	default:
		return fmt.Errorf("not a native Texture2D or Sprite file: %s", path)
	}
}

// convertToGltf 把 Model、Mesh 或 AnimationClip 导出为二进制 glTF（glb）
// 独立 Mesh 只含几何体，带骨架的导出需要用 .model 作为输入
// convertToGltf exports a Model, Mesh, or AnimationClip to binary glTF (glb)
// A standalone Mesh carries geometry only, and a skinned export needs the .model file as input
func (s *ConvertService) convertToGltf(ctx context.Context, path string, outPath string) error {
	switch {
	case KCESService.IsKCESModelFile(path):
		return s.model.ConvertModelToGLTF(ctx, path, outPath, targetGlb, maxConvertOutputBytes)
	case KCESService.IsKCESNativeMeshFile(path):
		return s.media.ConvertMeshToGLTF(ctx, path, outPath, targetGlb, maxConvertOutputBytes)
	case KCESService.IsKCESNativeAnimationClipFile(path):
		return s.media.ConvertAnimationClipToGLTF(ctx, path, outPath, targetGlb, maxConvertOutputBytes)
	default:
		return fmt.Errorf("not a KCES Model, native Mesh, or native AnimationClip file: %s", path)
	}
}

// convertFromGltf 把 glTF 或 GLB 转换回 .model 与 .mmesh 并写入输出目录
// outDir 为空时写到输入文件所在目录，与 MeidoSerialization CLI 的 gltf2model 默认行为一致
// convertFromGltf converts a glTF or GLB back into .model and .mmesh written to the output directory
// An empty outDir writes next to the input file, matching MeidoSerialization CLI's gltf2model default
func (s *ConvertService) convertFromGltf(ctx context.Context, path string, outDir string) (string, error) {
	if !KCESService.IsKCESGLTFFile(path) {
		return "", fmt.Errorf("not a glTF or GLB file: %s", path)
	}
	if outDir == "" {
		outDir = filepath.Dir(path)
	}
	if err := s.model.ConvertGLTFToModel(ctx, path, outDir, maxConvertOutputBytes); err != nil {
		return "", err
	}
	return outDir, nil
}

// convertAudio 无损提取 AudioClip 的内联编码载荷，输出扩展名由载荷探测决定
// convertAudio losslessly extracts an AudioClip's inline encoded payload with the extension chosen by payload detection
func (s *ConvertService) convertAudio(ctx context.Context, path string, outPath string) (string, error) {
	extension, err := s.media.DetectAudioClipExtension(ctx, path)
	if err != nil {
		return "", err
	}
	if outPath == "" {
		outPath = KCESService.NativeUnityMediaBasePath(path) + extension
	} else if filepath.Ext(outPath) == "" {
		outPath += extension
	}
	return outPath, s.media.ExtractAudioClip(ctx, path, outPath, maxConvertOutputBytes)
}

// maxImagePreviewBytes 是图片预览允许的 PNG 字节数上限，超过就不再传给前端
// 4K 纹理的 PNG 通常在个位数 MB，这个上限留了足够余量又不会把巨大贴图塞进 webview
// maxImagePreviewBytes caps the PNG bytes an image preview may carry to the frontend
// A 4K texture usually lands in the low single-digit megabytes, so this leaves headroom without pushing huge atlases into the webview
const maxImagePreviewBytes int64 = 24 << 20

// CanPreviewImage 判断文件是否为可渲染的原生 Texture2D 或 Sprite
// CanPreviewImage reports whether a file is a renderable native Texture2D or Sprite
func (s *ConvertService) CanPreviewImage(path string) bool {
	return KCESService.IsKCESNativeTexture2DFile(path) || KCESService.IsKCESNativeSpriteFile(path)
}

// PreviewImage 把原生 Texture2D 或 Sprite 解码为 PNG 并以 data URL 返回
// 库的转换接口是文件到文件，所以先写入临时目录再读回，返回前删除临时文件
// PreviewImage decodes a native Texture2D or Sprite into a PNG returned as a data URL
// The library converts file to file, so the PNG goes to a temporary directory and is removed before returning
func (s *ConvertService) PreviewImage(ctx context.Context, path string) (string, error) {
	if !s.CanPreviewImage(path) {
		return "", fmt.Errorf("not a native Texture2D or Sprite file: %s", path)
	}
	tempDir, err := os.MkdirTemp("", "aba-explorer-preview-")
	if err != nil {
		return "", fmt.Errorf("create preview directory: %w", err)
	}
	defer os.RemoveAll(tempDir)

	target := filepath.Join(tempDir, "preview.png")
	if err := s.convertToImage(ctx, path, target); err != nil {
		return "", err
	}
	info, err := os.Stat(target)
	if err != nil {
		return "", fmt.Errorf("stat decoded preview: %w", err)
	}
	if info.Size() > maxImagePreviewBytes {
		return "", fmt.Errorf("decoded preview needs %d bytes but the limit is %d", info.Size(), maxImagePreviewBytes)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return "", fmt.Errorf("read decoded preview: %w", err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(data), nil
}
