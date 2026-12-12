package human

import (
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/hovsep/fmesh"
	"github.com/hovsep/fmesh-examples/internal"
	"github.com/hovsep/fmesh-examples/simulation/life/organism/human/boundary"
	"github.com/hovsep/fmesh-examples/simulation/life/organism/human/controller"
	da "github.com/hovsep/fmesh-examples/simulation/life/organism/human/distributed_anatomy"
	"github.com/hovsep/fmesh-examples/simulation/life/organism/human/organ"
	"github.com/hovsep/fmesh-examples/simulation/life/organism/human/physiology"
	"github.com/hovsep/fmesh-examples/simulation/life/plugin/damage"
	"github.com/hovsep/fmesh-examples/simulation/life/plugin/perfusion"
	"github.com/hovsep/fmesh-examples/simulation/life/plugin/receptor"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/port"
)

const (
	meshName = "human_mesh"
)

// getHumanMesh builds the mesh that simulates the human being
func getHumanMesh() (*fmesh.FMesh, error) {
	// Create the mesh
	mesh, err := fmesh.New(meshName,
		fmesh.WithUnlimitedCycles(),
		fmesh.WithTimeLimit(5*time.Second),
		fmesh.WithLogger(slog.New(slog.NewTextHandler(os.Stdout, nil))),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create human mesh: %w", err)
	}

	components, err := getComponents()
	if err != nil {
		return nil, fmt.Errorf("getComponents: %w", err)
	}
	// Add components to the mesh
	for c := range components.All() {
		if err := mesh.AddComponents(c); err != nil {
			return nil, fmt.Errorf("failed to add components to human mesh: %w", err)
		}
	}

	// Do the wiring.
	//
	// Each of these is a named piece of anatomy rather than a step in a
	// sequence: the order they run in does not matter, only that all of them do.
	// Listing them says that much more plainly than a column of identical error
	// checks, and adding one is now a line rather than four.
	for _, wire := range []struct {
		name string
		wire func(*component.Collection) error
	}{
		{"wireBrain", wireBrain},
		{"wireCirculation", wireCirculation},
		{"wireVasculature", wireVasculature},
		{"wireTrauma", wireTrauma},
		{"wireHeart", wireHeart},
		{"wireAutotomicCoordination", wireAutotomicCoordination},
		{"wireDiaphragm", wireDiaphragm},
		{"wireRespiratoryBoundary", wireRespiratoryBoundary},
		{"wireLungs", wireLungs},
		{"wireBloodSystem", wireBloodSystem},
		{"wireMetabolism", wireMetabolism},
		{"wireAffect", wireAffect},
		{"wireDamage", wireDamage},
	} {
		if err := wire.wire(components); err != nil {
			return nil, fmt.Errorf("%s: %w", wire.name, err)
		}
	}

	if _, err := internal.HandleGraphFlag(mesh); err != nil {
		return nil, fmt.Errorf("handle graph flag: %w", err)
	}

	return mesh, nil
}

func wireBrain(components *component.Collection) error {
	return components.ByName("organ:brain").
		OutputByName("neural_drive").
		PipeTo(
			// Brain drives the autonomic coordination system
			components.ByName("physiology:autonomic_coordination").InputByName("neural_drive"),

			// Brain activity is observable
			components.ByName("physiology:observable_state").InputByName("brain_activity"),
		)
}

// wireCirculation connects every tissue that needs the blood to the bloodstream.
//
// The list is derived from the components themselves rather than written out:
// anything carrying the perfusion plugin gets the blood, and gives back what it
// has taken. Adding an organ to the circulation is therefore a matter of saying
// how much oxygen it needs, and nothing here changes -- the same principle the
// tick fan-out and the habitat's factor wiring already follow.
//
// Two reasons to want the blood, not one. A tissue may consume it, and a tissue
// may only listen to it, and a tissue may do both. Supplying only the consumers
// left the listeners holding a port that nothing was ever piped into:
// da:vasculature declared adrenaline receptors and read 0.0 from them forever, so
// the hormonal half of its vasoconstriction never happened. Only the consumers
// drain back, because only they take anything out.
func wireCirculation(components *component.Collection) error {
	blood := components.ByName("da:blood_system")

	for c := range components.All() {
		perfused := perfusion.IsPerfused(c)
		if c == blood || !(perfused || receptor.Listens(c)) {
			continue
		}

		// The tissue reads what is being delivered...
		if err := blood.OutputByName("venous_blood").PipeTo(c.InputByName(perfusion.SupplyPort)); err != nil {
			return fmt.Errorf("supplying %s: %w", c.Name(), err)
		}
		if !perfused {
			continue
		}
		// ...and, if it consumes any of it, returns what it has used and produced.
		if err := c.OutputByName(perfusion.ReturnPort).PipeTo(blood.InputByName("secretions")); err != nil {
			return fmt.Errorf("draining %s: %w", c.Name(), err)
		}
	}
	return nil
}

// wireVasculature closes the loop that defends blood pressure.
//
//	heart rate ─┐
//	blood volume├─> vasculature ─> pressure ─> baroreflex ─> heart rate
//	vascular tone┘
//
// It is a genuine cycle, and it is resolved the way the blood and the reservoirs
// already resolve theirs: the circulation publishes the pressure it achieved
// before folding in this tick's inputs, so the reflex reacts to a pressure that
// was real one tick ago rather than waiting on a value its own reaction
// produces.
func wireVasculature(components *component.Collection) error {
	vasculature := components.ByName("da:vasculature")
	obs := components.ByName("physiology:observable_state")

	if err := port.MultiPipe(
		// What the circulation needs to know.
		port.Pipe{From: components.ByName("organ:heart").OutputByName("rate"), To: vasculature.InputByName("heart_rate")},
		port.Pipe{From: components.ByName("physiology:autonomic_coordination").OutputByName("autonomic_tone"), To: vasculature.InputByName("autonomic_tone")},
		port.Pipe{From: components.ByName("da:blood_system").OutputByName("venous_blood"), To: vasculature.InputByName("venous_blood")},
	); err != nil {
		return err
	}

	// Pressure drives the reflex, and is worth watching.
	return port.MultiPipe(
		port.Pipe{From: vasculature.OutputByName("map"), To: components.ByName("physiology:autonomic_coordination").InputByName("map")},
		port.Pipe{From: vasculature.OutputByName("map"), To: obs.InputByName("mean_arterial_pressure")},
		// A pressure too low to perfuse with is itself an injury.
		port.Pipe{From: vasculature.OutputByName("map"), To: components.ByName("physiology:physiological_load").InputByName("map")},
		port.Pipe{From: vasculature.OutputByName("cardiac_output"), To: obs.InputByName("cardiac_output")},
		port.Pipe{From: vasculature.OutputByName("svr"), To: obs.InputByName("vascular_resistance")},
		port.Pipe{From: vasculature.OutputByName("stroke_volume"), To: obs.InputByName("stroke_volume")},
	)
}

// wireTrauma connects an injury to the circulation it empties.
//
// It is one pipe, and that is the point: the command says how much blood is
// leaving, and everything that follows -- falling preload, falling pressure, the
// baroreflex, the adrenal glands, the organs that starve -- happens because the
// physiology already works, not because anything here knows what a wound is.
func wireTrauma(components *component.Collection) error {
	return components.ByName("controller:trauma").OutputByName("blood_loss").PipeTo(
		components.ByName("da:blood_system").InputByName("blood_loss"),
	)
}

func wireAutotomicCoordination(components *component.Collection) error {
	return components.ByName("physiology:autonomic_coordination").OutputByName("autonomic_tone").PipeTo(
		// Affect the heart (cardiac bias)
		components.ByName("organ:heart").InputByName("autonomic_tone"),

		// Affect the diaphragm (respiratory bias)
		components.ByName("organ:diaphragm").InputByName("autonomic_tone"),

		// And provoke the glands, which answer the same stressor chemically --
		// slower to arrive than the nerve traffic, and far slower to leave.
		components.ByName("organ:adrenal").InputByName("autonomic_tone"),
	)
}

func wireHeart(components *component.Collection) error {
	if err := components.ByName("organ:heart").
		OutputByName("cardiac_activation").
		PipeTo(
			// Heart activity is observable
			components.ByName("physiology:observable_state").InputByName("heart_cardiac_activation"),
		); err != nil {
		return err
	}

	return components.ByName("organ:heart").
		OutputByName("rate").
		PipeTo(
			// Heart rate is observable
			components.ByName("physiology:observable_state").InputByName("heart_rate"),
		)
}

func wireDiaphragm(components *component.Collection) error {
	if err := components.ByName("organ:diaphragm").
		OutputByName("pleural_pressure").
		PipeTo(
			// Pleural pressure is observable
			components.ByName("physiology:observable_state").InputByName("pleural_pressure"),

			// And it drives the lungs
			components.ByName("organ:lung_left").InputByName("pleural_pressure"),
			components.ByName("organ:lung_right").InputByName("pleural_pressure"),
		); err != nil {
		return err
	}

	return components.ByName("organ:diaphragm").
		OutputByName("respiratory_rate").
		PipeTo(
			// Respiratory rate is observable
			components.ByName("physiology:observable_state").InputByName("respiratory_rate"),
		)
}

func wireRespiratoryBoundary(components *component.Collection) error {
	// Air flows from respiratory system to lungs and is observable
	return components.ByName("boundary:respiratory").OutputByName("inspired_gas").PipeTo(
		components.ByName("organ:lung_left").InputByName("inspired_gas"),
		components.ByName("organ:lung_right").InputByName("inspired_gas"),
		components.ByName("physiology:observable_state").InputByName("inspired_gas"),
	)
}

func wireLungs(components *component.Collection) error {
	for _, side := range []string{"left", "right"} {
		c := components.ByName("organ:lung_" + side)
		obs := components.ByName("physiology:observable_state")
		if err := c.OutputByName("volume").PipeTo(
			obs.InputByName("lung_" + side + "_volume"),
		); err != nil {
			return err
		}
		if err := c.OutputByName("flow").PipeTo(
			obs.InputByName("lung_" + side + "_flow"),
		); err != nil {
			return err
		}
		if err := c.OutputByName("alveolar_pressure").PipeTo(
			obs.InputByName("lung_" + side + "_alveolar_pressure"),
		); err != nil {
			return err
		}
		if err := c.OutputByName("exhaled_gas").PipeTo(
			obs.InputByName("lung_" + side + "_exhaled_gas"),
		); err != nil {
			return err
		}
		if err := c.OutputByName("alveolar_gas").PipeTo(
			obs.InputByName("lung_" + side + "_alveolar_gas"),
		); err != nil {
			return err
		}
	}
	return nil
}

// wireMetabolism connects what the body takes in to what becomes of it.
//
// The chain is deliberately one-directional -- mouth to gut to reservoirs -- with
// the single exception of body_state, which physiology:physiological_state
// broadcasts before it integrates. That is what lets the kidney and the skin read
// the current hydration without forming a cycle the mesh could not converge.
func wireMetabolism(components *component.Collection) error {
	intake := components.ByName("controller:intake")
	ingestion := components.ByName("boundary:ingestion")
	gi := components.ByName("da:gi_tract")
	kidney := components.ByName("organ:kidney")
	skin := components.ByName("da:skin")
	bodyState := components.ByName("physiology:physiological_state")
	excretion := components.ByName("controller:excretion")
	physical := components.ByName("controller:physical_stress")
	obs := components.ByName("physiology:observable_state")

	// Mouth to stomach.
	if err := intake.OutputByName("intake_intent").PipeTo(
		ingestion.InputByName("intake_intent"),
	); err != nil {
		return err
	}
	if err := ingestion.OutputByName("nutrient_load").PipeTo(gi.InputByName("nutrient_load")); err != nil {
		return err
	}
	if err := ingestion.OutputByName("hydration_load").PipeTo(gi.InputByName("hydration_load")); err != nil {
		return err
	}

	// Stomach to body.
	if err := gi.OutputByName("absorption").PipeTo(bodyState.InputByName("absorption")); err != nil {
		return err
	}

	// Exertion sets the burn rate and tires the muscles.
	muscular := components.ByName("da:muscular_system")
	if err := physical.OutputByName("physical_load").PipeTo(
		bodyState.InputByName("physical_load"),
		muscular.InputByName("physical_load"),
	); err != nil {
		return err
	}

	// The glucose loop closes here.
	//
	//	glycemia -> blood -> pancreas -> insulin/glucagon -> blood -> liver
	//	                                                              |
	//	                        glycemia <- reservoir <- glucose_flux -+
	//
	// Only the last hop is a wire; everything before it travels as a substance in
	// the bloodstream, which is why adding the whole axis touched no component
	// that was not part of it. The cycle is resolved the way the others are: the
	// reservoir publishes glycemia before integrating, so the pancreas tastes a
	// sugar that was real a tick ago rather than one its own answer produced.
	if err := components.ByName("organ:liver").OutputByName("glucose_flux").PipeTo(
		bodyState.InputByName("hepatic_glucose"),
	); err != nil {
		return err
	}

	// The blood carries the reservoir's glucose to the organs that draw on it
	// (the brain), so the gut ultimately reaches the brain through the bloodstream.
	if err := bodyState.OutputByName("glycemia").PipeTo(components.ByName("da:blood_system").InputByName("glucose")); err != nil {
		return err
	}

	// The reservoirs, broadcast to everything that needs to know them.
	if err := bodyState.OutputByName("body_state").PipeTo(
		kidney.InputByName("body_state"),
		skin.InputByName("body_state"),
		components.ByName("physiology:affect").InputByName("body_state"),
	); err != nil {
		return err
	}

	// Water leaving the body, from both routes.
	if err := kidney.OutputByName("losses").PipeTo(bodyState.InputByName("losses")); err != nil {
		return err
	}
	if err := skin.OutputByName("losses").PipeTo(bodyState.InputByName("losses")); err != nil {
		return err
	}

	// The skin's environmental heating/cooling reaches the core temperature.
	if err := skin.OutputByName("temperature_change").PipeTo(bodyState.InputByName("thermal")); err != nil {
		return err
	}

	// Voiding.
	if err := excretion.OutputByName("urine_out").PipeTo(kidney.InputByName("void")); err != nil {
		return err
	}
	if err := excretion.OutputByName("feces_out").PipeTo(gi.InputByName("void")); err != nil {
		return err
	}

	// Observation.
	return port.MultiPipe(
		port.Pipe{From: bodyState.OutputByName("hydration"), To: obs.InputByName("hydration")},
		port.Pipe{From: bodyState.OutputByName("glycemia"), To: obs.InputByName("glycemia")},
		port.Pipe{From: bodyState.OutputByName("energy"), To: obs.InputByName("energy")},
		port.Pipe{From: bodyState.OutputByName("body_temperature"), To: obs.InputByName("body_temperature")},
		port.Pipe{From: gi.OutputByName("stomach_fill"), To: obs.InputByName("stomach_fill")},
		port.Pipe{From: skin.OutputByName("sweat_rate"), To: obs.InputByName("sweat_rate")},
		port.Pipe{From: skin.OutputByName("shiver_rate"), To: obs.InputByName("shiver_rate")},
		port.Pipe{From: muscular.OutputByName("fatigue"), To: obs.InputByName("fatigue")},
	)
}

// wireAffect feeds the body's condition to the part of it that has opinions.
func wireAffect(components *component.Collection) error {
	affect := components.ByName("physiology:affect")
	gi := components.ByName("da:gi_tract")
	kidney := components.ByName("organ:kidney")
	obs := components.ByName("physiology:observable_state")

	// Bladder and bowel are both an observable number and something the body
	// feels, so each goes to two places.
	if err := kidney.OutputByName("bladder_fill").PipeTo(
		affect.InputByName("bladder_fill"),
		obs.InputByName("bladder_fill"),
	); err != nil {
		return err
	}
	if err := gi.OutputByName("bowel_fill").PipeTo(
		affect.InputByName("bowel_fill"),
		obs.InputByName("bowel_fill"),
	); err != nil {
		return err
	}

	if err := components.ByName("da:blood_system").OutputByName("venous_blood").PipeTo(
		affect.InputByName("venous_blood"),
	); err != nil {
		return err
	}
	// Both loads also reach the autonomic system, which is what makes a running
	// or frightened body's pulse answer. Feeling tired and being tachycardic are
	// two readings of one stressor, so they come off the same signal.
	//
	// The physical load goes to the circulation as well, and not through the
	// autonomic system: working muscle opens its own arterioles by chemistry
	// rather than by nerve, and keeping the two paths separate is what lets the
	// vessels answer exercise and fright differently.
	autonomicTone := components.ByName("physiology:autonomic_coordination")
	if err := components.ByName("controller:physical_stress").OutputByName("physical_load").PipeTo(
		affect.InputByName("physical_load"),
		autonomicTone.InputByName("physical_load"),
		components.ByName("da:vasculature").InputByName("physical_load"),
	); err != nil {
		return err
	}
	if err := components.ByName("controller:mental_stress").OutputByName("mental_load").PipeTo(
		affect.InputByName("mental_load"),
		autonomicTone.InputByName("mental_load"),
	); err != nil {
		return err
	}

	return affect.OutputByName("feelings").PipeTo(obs.InputByName("feelings"))
}

// damagedOrgans maps each organ's short name (as the damage plugin and
// physiology:physiological_load know it) to the component that carries the plugin.
func damagedOrgans(components *component.Collection) map[string]*component.Component {
	return map[string]*component.Component{
		"brain":      components.ByName("organ:brain"),
		"heart":      components.ByName("organ:heart"),
		"diaphragm":  components.ByName("organ:diaphragm"),
		"lung_left":  components.ByName("organ:lung_left"),
		"lung_right": components.ByName("organ:lung_right"),
		"kidney":     components.ByName("organ:kidney"),
		"liver":      components.ByName("organ:liver"),
		"pancreas":   components.ByName("organ:pancreas"),
	}
}

// wireDamage connects the death cascade: what the body's condition does to its
// organs, what smoking does to the lungs, and how each organ's damage is observed.
func wireDamage(components *component.Collection) error {
	load := components.ByName("physiology:physiological_load")
	bodyState := components.ByName("physiology:physiological_state")
	blood := components.ByName("da:blood_system")
	obs := components.ByName("physiology:observable_state")
	organs := damagedOrgans(components)

	// The heart hears how hot the body is, which is why a fever comes with a
	// fast pulse.
	if err := bodyState.OutputByName("body_state").PipeTo(
		organs["heart"].InputByName("body_state")); err != nil {
		return err
	}

	// Tissue injury is judged on oxygen delivery, which needs the flow as well
	// as what the blood is carrying.
	if err := components.ByName("da:vasculature").OutputByName("cardiac_output").PipeTo(
		load.InputByName("cardiac_output")); err != nil {
		return err
	}

	// The damage engine reads the reservoirs and the blood.
	if err := bodyState.OutputByName("body_state").PipeTo(load.InputByName("body_state")); err != nil {
		return err
	}
	if err := blood.OutputByName("venous_blood").PipeTo(load.InputByName("venous_blood")); err != nil {
		return err
	}

	for name, organ := range organs {
		// Reservoir stress injures the organ.
		if err := load.OutputByName(name + "_damage").PipeTo(organ.InputByName(damage.InputPort)); err != nil {
			return err
		}
		// Each organ's damage level is observable.
		if err := organ.OutputByName(damage.LevelOutput).PipeTo(obs.InputByName(name + "_damage")); err != nil {
			return err
		}
	}

	// Whatever the air was carrying injures the lungs, which is where it
	// arrived. Smoke is breathed rather than swallowed, so this comes from the
	// airway and not from the mouth.
	return components.ByName("boundary:respiratory").OutputByName("substance_load").PipeTo(
		organs["lung_left"].InputByName(damage.InputPort),
		organs["lung_right"].InputByName(damage.InputPort),
	)
}

// getComponents returns the collection of human components (organs, systems, etc.)
func getComponents() (*component.Collection, error) {
	resp, err := boundary.GetRespiratory()
	if err != nil {
		return nil, fmt.Errorf("boundary.GetRespiratory: %w", err)
	}
	autonomic, err := physiology.GetAutonomicCoordination()
	if err != nil {
		return nil, fmt.Errorf("physiology.GetAutonomicCoordination: %w", err)
	}
	obsState, err := physiology.GetObservableState()
	if err != nil {
		return nil, fmt.Errorf("physiology.GetObservableState: %w", err)
	}
	brain, err := organ.GetBrain()
	if err != nil {
		return nil, fmt.Errorf("organ.GetBrain: %w", err)
	}
	heart, err := organ.GetHeart()
	if err != nil {
		return nil, fmt.Errorf("organ.GetHeart: %w", err)
	}
	diaphragm, err := organ.GetDiaphragm()
	if err != nil {
		return nil, fmt.Errorf("organ.GetDiaphragm: %w", err)
	}
	lungLeft, err := organ.GetLung(organ.Left)
	if err != nil {
		return nil, fmt.Errorf("organ.GetLung(left): %w", err)
	}
	lungRight, err := organ.GetLung(organ.Right)
	if err != nil {
		return nil, fmt.Errorf("organ.GetLung(right): %w", err)
	}
	blood, err := da.GetBloodSystem()
	if err != nil {
		return nil, fmt.Errorf("da.GetBloodSystem: %w", err)
	}
	vasculature, err := da.GetVasculature()
	if err != nil {
		return nil, fmt.Errorf("da.GetVasculature: %w", err)
	}
	adrenal, err := organ.GetAdrenal()
	if err != nil {
		return nil, fmt.Errorf("organ.GetAdrenal: %w", err)
	}
	pancreas, err := organ.GetPancreas()
	if err != nil {
		return nil, fmt.Errorf("organ.GetPancreas: %w", err)
	}
	liver, err := organ.GetLiver()
	if err != nil {
		return nil, fmt.Errorf("organ.GetLiver: %w", err)
	}

	// Controllers are the body's command surface: every instruction from outside
	// the simulation ("eat", "run", "urinate") is addressed to one of these.
	intake, err := controller.GetIntake()
	if err != nil {
		return nil, fmt.Errorf("controller.GetIntake: %w", err)
	}
	excretion, err := controller.GetExcretion()
	if err != nil {
		return nil, fmt.Errorf("controller.GetExcretion: %w", err)
	}
	physical, err := controller.GetPhysical()
	if err != nil {
		return nil, fmt.Errorf("controller.GetPhysical: %w", err)
	}
	mental, err := controller.GetMental()
	if err != nil {
		return nil, fmt.Errorf("controller.GetMental: %w", err)
	}
	trauma, err := controller.GetTrauma()
	if err != nil {
		return nil, fmt.Errorf("controller.GetTrauma: %w", err)
	}
	// The metabolic loop: what is swallowed, what becomes of it, what is lost,
	// and how the body feels about the result.
	ingestion, err := boundary.GetIngestion()
	if err != nil {
		return nil, fmt.Errorf("boundary.GetIngestion: %w", err)
	}
	gi, err := da.GetGITract()
	if err != nil {
		return nil, fmt.Errorf("da.GetGITract: %w", err)
	}
	kidney, err := organ.GetKidney()
	if err != nil {
		return nil, fmt.Errorf("organ.GetKidney: %w", err)
	}
	skin, err := da.GetSkin()
	if err != nil {
		return nil, fmt.Errorf("da.GetSkin: %w", err)
	}
	bodyState, err := physiology.GetPhysiologicalState()
	if err != nil {
		return nil, fmt.Errorf("physiology.GetPhysiologicalState: %w", err)
	}
	affect, err := physiology.GetAffect()
	if err != nil {
		return nil, fmt.Errorf("physiology.GetAffect: %w", err)
	}
	muscular, err := da.GetMuscularSystem()
	if err != nil {
		return nil, fmt.Errorf("da.GetMuscularSystem: %w", err)
	}
	load, err := physiology.GetPhysiologicalLoad()
	if err != nil {
		return nil, fmt.Errorf("physiology.GetPhysiologicalLoad: %w", err)
	}

	coll := component.NewCollection()
	if err := coll.Add(
		resp,
		blood,
		vasculature,
		adrenal,
		pancreas,
		liver,
		autonomic,
		obsState,
		brain,
		heart,
		diaphragm,
		lungLeft,
		lungRight,
		intake,
		excretion,
		physical,
		mental,
		trauma,
		ingestion,
		gi,
		kidney,
		skin,
		bodyState,
		affect,
		muscular,
		load,
	); err != nil {
		return nil, fmt.Errorf("failed to build human components: %w", err)
	}
	return coll, nil
}

func wireBloodSystem(components *component.Collection) error {
	blood := components.ByName("da:blood_system")
	obsState := components.ByName("physiology:observable_state")

	for _, side := range []string{string(organ.Left), string(organ.Right)} {
		lung := components.ByName("organ:lung_" + side)

		// Lung airflow drives blood gas exchange (>0 inhaling, <0 exhaling)
		if err := lung.OutputByName("flow").PipeTo(
			blood.InputByName("airflow"),
		); err != nil {
			return err
		}

		// And each lung says what oxygen tension it is offering, which is what
		// the blood loads toward. Both arrive on the same port and the blood
		// averages them, so this is the wire that carries altitude, a barochamber
		// or an oxygen mask into the circulation without any of them being named.
		if err := lung.OutputByName("alveolar_po2").PipeTo(
			blood.InputByName("alveolar_po2"),
		); err != nil {
			return err
		}

		// Carbon monoxide in the air crosses into the blood here. Each lung
		// contributes what its own share of the breathing took up, and the two
		// sum on the substance bus, so a body with one working lung is poisoned
		// at half the rate -- which is correct, and which nothing had to arrange.
		if err := lung.OutputByName("carbon_monoxide").PipeTo(
			blood.InputByName("secretions"),
		); err != nil {
			return err
		}

		// Venous blood feeds back to each lung
		if err := blood.OutputByName("venous_blood").PipeTo(
			lung.InputByName("venous_blood"),
		); err != nil {
			return err
		}
	}

	// The blood gases are observable, both as the composite the organs read and
	// as the individual readings a clinician would look at -- and they are what
	// the chemoreceptors are reading when they decide how hard to breathe.
	return port.MultiPipe(
		port.Pipe{From: blood.OutputByName("venous_blood"), To: obsState.InputByName("venous_blood")},
		port.Pipe{From: blood.OutputByName("venous_blood"), To: components.ByName("physiology:autonomic_coordination").InputByName("venous_blood")},
		port.Pipe{From: blood.OutputByName("spo2"), To: obsState.InputByName("blood_spo2")},
		port.Pipe{From: blood.OutputByName("pao2"), To: obsState.InputByName("blood_pao2")},
		port.Pipe{From: blood.OutputByName("paco2"), To: obsState.InputByName("blood_paco2")},
	)
}
