package comfy

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"sort"
	"strings"
)

// FieldSpec describes an editable input extracted from a ComfyUI API workflow graph.
type FieldSpec struct {
	Key        string   `json:"key"`
	Label      string   `json:"label"`
	NodeID     string   `json:"node_id"`
	InputName  string   `json:"input_name"`
	Type       string   `json:"type"` // "textarea", "text", "number", "select", "image", "seed"
	Default    any      `json:"default"`
	Min        *float64 `json:"min,omitempty"`
	Max        *float64 `json:"max,omitempty"`
	Step       *float64 `json:"step,omitempty"`
	Options    []string `json:"options,omitempty"`
	ModelGroup string   `json:"model_group,omitempty"` // "checkpoints", "loras", "unet", "vae"
	Order      int      `json:"order"`
}

// Node represents a single node inside a ComfyUI API-format workflow JSON.
type Node struct {
	ClassType string         `json:"class_type"`
	Inputs    map[string]any `json:"inputs"`
	Meta      *struct {
		Title string `json:"title"`
	} `json:"_meta,omitempty"`
}

// BuiltinTemplate defines a starter workflow bundled with Blaco.
type BuiltinTemplate struct {
	ID             string
	Name           string
	Description    string
	Category       string
	RecommendedGPU string
	GraphJSON      string
}

func ptr(v float64) *float64 { return &v }

// ParseWorkflowFields inspects a ComfyUI API workflow JSON and generates clean
// mobile- and desktop-friendly form fields automatically.
func ParseWorkflowFields(rawJSON string) ([]FieldSpec, error) {
	var graph map[string]Node
	if err := json.Unmarshal([]byte(rawJSON), &graph); err != nil {
		return nil, fmt.Errorf("invalid workflow JSON: %w", err)
	}
	if len(graph) == 0 {
		return nil, fmt.Errorf("workflow JSON contains no nodes")
	}

	// Identify which CLIPTextEncode nodes are linked to KSampler negative vs positive inputs.
	positiveNodes := map[string]bool{}
	negativeNodes := map[string]bool{}
	for _, node := range graph {
		if node.ClassType == "KSampler" || node.ClassType == "KSamplerAdvanced" {
			if linkID := linkedNodeID(node.Inputs["positive"]); linkID != "" {
				positiveNodes[linkID] = true
			}
			if linkID := linkedNodeID(node.Inputs["negative"]); linkID != "" {
				negativeNodes[linkID] = true
			}
		}
	}

	nodeIDs := make([]string, 0, len(graph))
	for id := range graph {
		nodeIDs = append(nodeIDs, id)
	}
	sort.Strings(nodeIDs)

	var fields []FieldSpec
	for _, id := range nodeIDs {
		node := graph[id]
		title := ""
		if node.Meta != nil {
			title = node.Meta.Title
		}
		lowerTitle := strings.ToLower(title)

		switch node.ClassType {
		case "CLIPTextEncode":
			if val, ok := node.Inputs["text"].(string); ok {
				isNeg := negativeNodes[id] || strings.Contains(lowerTitle, "negative") || strings.Contains(lowerTitle, "负")
				label := "Prompt"
				order := 10
				if isNeg {
					label = "Negative Prompt"
					order = 20
				} else if title != "" && !positiveNodes[id] {
					label = title
					order = 15
				}
				fields = append(fields, FieldSpec{
					Key:       fmt.Sprintf("%s.text", id),
					Label:     label,
					NodeID:    id,
					InputName: "text",
					Type:      "textarea",
					Default:   val,
					Order:     order,
				})
			}

		case "LoadImage":
			if val, ok := node.Inputs["image"].(string); ok {
				label := "Reference Image"
				if title != "" {
					label = title
				}
				fields = append(fields, FieldSpec{
					Key:       fmt.Sprintf("%s.image", id),
					Label:     label,
					NodeID:    id,
					InputName: "image",
					Type:      "image",
					Default:   val,
					Order:     25,
				})
			}

		case "CheckpointLoaderSimple":
			if val, ok := node.Inputs["ckpt_name"].(string); ok {
				fields = append(fields, FieldSpec{
					Key:        fmt.Sprintf("%s.ckpt_name", id),
					Label:      "Checkpoint Model",
					NodeID:     id,
					InputName:  "ckpt_name",
					Type:       "select",
					Default:    val,
					ModelGroup: "checkpoints",
					Order:      30,
				})
			}

		case "UNETLoader":
			if val, ok := node.Inputs["unet_name"].(string); ok {
				fields = append(fields, FieldSpec{
					Key:        fmt.Sprintf("%s.unet_name", id),
					Label:      "Diffusion Model (UNET)",
					NodeID:     id,
					InputName:  "unet_name",
					Type:       "select",
					Default:    val,
					ModelGroup: "unet",
					Order:      30,
				})
			}

		case "LoraLoader":
			if val, ok := node.Inputs["lora_name"].(string); ok {
				fields = append(fields, FieldSpec{
					Key:        fmt.Sprintf("%s.lora_name", id),
					Label:      "LoRA",
					NodeID:     id,
					InputName:  "lora_name",
					Type:       "select",
					Default:    val,
					ModelGroup: "loras",
					Order:      35,
				})
			}
			if val, ok := node.Inputs["strength_model"].(float64); ok {
				fields = append(fields, FieldSpec{
					Key:       fmt.Sprintf("%s.strength_model", id),
					Label:     "LoRA Strength",
					NodeID:    id,
					InputName: "strength_model",
					Type:      "number",
					Default:   val,
					Min:       ptr(0),
					Max:       ptr(2),
					Step:      ptr(0.05),
					Order:     36,
				})
			}

		case "EmptyLatentImage", "EmptySD3LatentImage":
			if val, ok := node.Inputs["width"].(float64); ok {
				fields = append(fields, FieldSpec{
					Key:       fmt.Sprintf("%s.width", id),
					Label:     "Width",
					NodeID:    id,
					InputName: "width",
					Type:      "number",
					Default:   val,
					Min:       ptr(256),
					Max:       ptr(2048),
					Step:      ptr(64),
					Order:     40,
				})
			}
			if val, ok := node.Inputs["height"].(float64); ok {
				fields = append(fields, FieldSpec{
					Key:       fmt.Sprintf("%s.height", id),
					Label:     "Height",
					NodeID:    id,
					InputName: "height",
					Type:      "number",
					Default:   val,
					Min:       ptr(256),
					Max:       ptr(2048),
					Step:      ptr(64),
					Order:     41,
				})
			}
			if val, ok := node.Inputs["batch_size"].(float64); ok {
				fields = append(fields, FieldSpec{
					Key:       fmt.Sprintf("%s.batch_size", id),
					Label:     "Batch Size",
					NodeID:    id,
					InputName: "batch_size",
					Type:      "number",
					Default:   val,
					Min:       ptr(1),
					Max:       ptr(8),
					Step:      ptr(1),
					Order:     42,
				})
			}

		case "KSampler", "KSamplerAdvanced":
			if val, ok := node.Inputs["steps"].(float64); ok {
				fields = append(fields, FieldSpec{
					Key:       fmt.Sprintf("%s.steps", id),
					Label:     "Steps",
					NodeID:    id,
					InputName: "steps",
					Type:      "number",
					Default:   val,
					Min:       ptr(1),
					Max:       ptr(100),
					Step:      ptr(1),
					Order:     50,
				})
			}
			if val, ok := node.Inputs["cfg"].(float64); ok {
				fields = append(fields, FieldSpec{
					Key:       fmt.Sprintf("%s.cfg", id),
					Label:     "CFG Scale",
					NodeID:    id,
					InputName: "cfg",
					Type:      "number",
					Default:   val,
					Min:       ptr(1),
					Max:       ptr(20),
					Step:      ptr(0.5),
					Order:     51,
				})
			}
			if val, ok := node.Inputs["denoise"].(float64); ok && val < 1.0 {
				fields = append(fields, FieldSpec{
					Key:       fmt.Sprintf("%s.denoise", id),
					Label:     "Denoise Strength",
					NodeID:    id,
					InputName: "denoise",
					Type:      "number",
					Default:   val,
					Min:       ptr(0.05),
					Max:       ptr(1.0),
					Step:      ptr(0.05),
					Order:     52,
				})
			}
			if val, ok := node.Inputs["seed"].(float64); ok {
				fields = append(fields, FieldSpec{
					Key:       fmt.Sprintf("%s.seed", id),
					Label:     "Seed (-1 = Random)",
					NodeID:    id,
					InputName: "seed",
					Type:      "seed",
					Default:   val,
					Order:     55,
				})
			}
			if val, ok := node.Inputs["sampler_name"].(string); ok {
				fields = append(fields, FieldSpec{
					Key:       fmt.Sprintf("%s.sampler_name", id),
					Label:     "Sampler",
					NodeID:    id,
					InputName: "sampler_name",
					Type:      "select",
					Default:   val,
					Options:   []string{"euler", "euler_ancestral", "dpmpp_2m", "dpmpp_2m_sde", "dpmpp_sde", "uni_pc"},
					Order:     60,
				})
			}
		}
	}

	sort.SliceStable(fields, func(i, j int) bool {
		if fields[i].Order != fields[j].Order {
			return fields[i].Order < fields[j].Order
		}
		return fields[i].Key < fields[j].Key
	})

	return fields, nil
}

func linkedNodeID(v any) string {
	arr, ok := v.([]any)
	if !ok || len(arr) == 0 {
		return ""
	}
	if s, ok := arr[0].(string); ok {
		return s
	}
	return ""
}

// PatchWorkflow applies user form parameters (keyed by "<nodeID>.<inputName>")
// onto a ComfyUI API workflow JSON and resolves random seeds (-1).
func PatchWorkflow(rawJSON string, params map[string]any) (string, map[string]any, error) {
	var graph map[string]map[string]any
	if err := json.Unmarshal([]byte(rawJSON), &graph); err != nil {
		return "", nil, fmt.Errorf("parse workflow: %w", err)
	}

	resolved := make(map[string]any, len(params))
	for k, v := range params {
		parts := strings.SplitN(k, ".", 2)
		if len(parts) != 2 {
			continue
		}
		nodeID, inputName := parts[0], parts[1]
		node, ok := graph[nodeID]
		if !ok {
			continue
		}
		inputs, ok := node["inputs"].(map[string]any)
		if !ok {
			continue
		}

		// Handle random seed (-1).
		if inputName == "seed" {
			if f, ok := toFloat(v); ok && f < 0 {
				v = float64(rand.Int63n(9_000_000_000) + 1_000_000)
			}
		}
		inputs[inputName] = v
		resolved[k] = v
	}

	out, err := json.Marshal(graph)
	if err != nil {
		return "", nil, err
	}
	return string(out), resolved, nil
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	default:
		return 0, false
	}
}

// BuiltinTemplates returns starter ComfyUI API workflows for instant onboarding.
func BuiltinTemplates() []BuiltinTemplate {
	return []BuiltinTemplate{
		{
			ID:             "sdxl-t2i",
			Name:           "SDXL Text-to-Image",
			Description:    "Clean SDXL 1.0 text-to-image workflow tuned for low-VRAM Colab T4 / L4 GPUs.",
			Category:       "Text to Image",
			RecommendedGPU: "T4",
			GraphJSON: `{
  "3": {
    "class_type": "KSampler",
    "_meta": {"title": "KSampler"},
    "inputs": {
      "cfg": 7,
      "denoise": 1,
      "latent_image": ["5", 0],
      "model": ["4", 0],
      "negative": ["7", 0],
      "positive": ["6", 0],
      "sampler_name": "dpmpp_2m",
      "scheduler": "karras",
      "seed": -1,
      "steps": 24
    }
  },
  "4": {
    "class_type": "CheckpointLoaderSimple",
    "_meta": {"title": "Load Checkpoint"},
    "inputs": {
      "ckpt_name": "sd_xl_base_1.0.safetensors"
    }
  },
  "5": {
    "class_type": "EmptyLatentImage",
    "_meta": {"title": "Image Size"},
    "inputs": {
      "batch_size": 1,
      "height": 1024,
      "width": 1024
    }
  },
  "6": {
    "class_type": "CLIPTextEncode",
    "_meta": {"title": "Positive Prompt"},
    "inputs": {
      "clip": ["4", 1],
      "text": "architectural minimalist greenhouse at sunrise, warm golden light, crisp botanical details, editorial photography"
    }
  },
  "7": {
    "class_type": "CLIPTextEncode",
    "_meta": {"title": "Negative Prompt"},
    "inputs": {
      "clip": ["4", 1],
      "text": "blurry, low quality, watermark, text artifacts, overexposed"
    }
  },
  "8": {
    "class_type": "VAEDecode",
    "inputs": {"samples": ["3", 0], "vae": ["4", 2]}
  },
  "9": {
    "class_type": "SaveImage",
    "inputs": {"filename_prefix": "blaco_sdxl", "images": ["8", 0]}
  }
}`,
		},
		{
			ID:             "flux-schnell-t2i",
			Name:           "Flux Schnell Fast T2I",
			Description:    "4-step high-speed Flux.1 Schnell generation optimized for L4 / A100 instances.",
			Category:       "Text to Image",
			RecommendedGPU: "L4",
			GraphJSON: `{
  "1": {
    "class_type": "UNETLoader",
    "_meta": {"title": "Load Flux UNET"},
    "inputs": {
      "unet_name": "flux1-schnell-fp8.safetensors",
      "weight_dtype": "fp8_e4m3fn"
    }
  },
  "2": {
    "class_type": "CLIPTextEncode",
    "_meta": {"title": "Positive Prompt"},
    "inputs": {
      "clip": ["1", 0],
      "text": "industrial design aluminum synthesizer on warm oak desk, studio softbox lighting, tactile knobs, 50mm lens"
    }
  },
  "3": {
    "class_type": "EmptySD3LatentImage",
    "_meta": {"title": "Canvas"},
    "inputs": {"batch_size": 1, "height": 1024, "width": 1024}
  },
  "4": {
    "class_type": "KSampler",
    "_meta": {"title": "Flux Sampler"},
    "inputs": {
      "cfg": 1,
      "denoise": 1,
      "latent_image": ["3", 0],
      "model": ["1", 0],
      "positive": ["2", 0],
      "sampler_name": "euler",
      "scheduler": "simple",
      "seed": -1,
      "steps": 4
    }
  },
  "5": {
    "class_type": "SaveImage",
    "inputs": {"filename_prefix": "blaco_flux", "images": ["4", 0]}
  }
}`,
		},
		{
			ID:             "sdxl-i2i",
			Name:           "SDXL Image-to-Image",
			Description:    "Transform or stylize an input image stored in Google Drive /Blaco/input/.",
			Category:       "Image to Image",
			RecommendedGPU: "T4",
			GraphJSON: `{
  "1": {
    "class_type": "CheckpointLoaderSimple",
    "inputs": {"ckpt_name": "sd_xl_base_1.0.safetensors"}
  },
  "2": {
    "class_type": "LoadImage",
    "_meta": {"title": "Input Image"},
    "inputs": {"image": "sample_reference.png"}
  },
  "3": {
    "class_type": "VAEEncode",
    "inputs": {"pixels": ["2", 0], "vae": ["1", 2]}
  },
  "4": {
    "class_type": "CLIPTextEncode",
    "_meta": {"title": "Positive Prompt"},
    "inputs": {
      "clip": ["1", 1],
      "text": "cinematic oil painting adaptation, rich brushwork, soft coastal twilight"
    }
  },
  "5": {
    "class_type": "CLIPTextEncode",
    "_meta": {"title": "Negative Prompt"},
    "inputs": {
      "clip": ["1", 1],
      "text": "lowres, distorted, noisy"
    }
  },
  "6": {
    "class_type": "KSampler",
    "inputs": {
      "cfg": 6.5,
      "denoise": 0.6,
      "latent_image": ["3", 0],
      "model": ["1", 0],
      "negative": ["5", 0],
      "positive": ["4", 0],
      "sampler_name": "dpmpp_2m",
      "scheduler": "karras",
      "seed": -1,
      "steps": 22
    }
  },
  "7": {
    "class_type": "VAEDecode",
    "inputs": {"samples": ["6", 0], "vae": ["1", 2]}
  },
  "8": {
    "class_type": "SaveImage",
    "inputs": {"filename_prefix": "blaco_i2i", "images": ["7", 0]}
  }
}`,
		},
	}
}
