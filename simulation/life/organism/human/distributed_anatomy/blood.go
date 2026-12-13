package da

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/hovsep/fmesh-examples/simulation/life/bloodstream"
	"github.com/hovsep/fmesh-examples/simulation/sim/mathx"
	"github.com/hovsep/fmesh-examples/simulation/sim/simtime"
	"github.com/hovsep/fmesh/component"
	"github.com/hovsep/fmesh/signal"
)

var (
	// Content is the stored quantity: oxygen actually carried, in mL per dL.
	//
	// Organs take oxygen out by the millilitre, so millilitres are what has to be
	// tracked. Tension and saturation are what a clinician reads, so they are
	// derived and published -- and the direction matters, because the two part
	// company exactly when a patient is in trouble. Bleed a body, or bind its
	// hemoglobin up with carbon monoxide, and the content collapses while the
	// tension and the saturation sit there looking normal.
	//
	// This used to be stored the other way round, as saturation. It worked until
	// something needed oxygen that hemoglobin was not carrying: saturation stops
	// at 100, so the tension derived from it stopped too, and hyperbaric oxygen
	// -- entirely a story about oxygen dissolved in plasma -- was inexpressible.
	stateContent      string = "CaO2"
	stateCarboxy      string = "COHb"
	stateHemoglobin   string = "hemoglobin"
	stateVolume       string = "volume_l"
	statePaCO2        string = "PaCO2"
	stateGlucoseLevel string = "glucose_level"
	stateVentilation  string = "ventilation"

	// Circulating hormone levels, keyed by hormone name.
	stateHormonePrefix        = "hormone_"
	stateDt            string = "dt" // last known tick duration (seconds)
)

const (
	// Inhale approach rates: a fractional-per-second pull toward what the lungs
	// offer, proportional to the remaining gap, so nothing overshoots.
	o2InhaleGain = 6.0
)

// defaultDt matches the habitat's per-tick duration (10 ms); used as a fallback
// before the first time signal is seen.
const defaultDt = 0.01

func GetBloodSystem() (*component.Component, error) {
	c, err := component.New("da:blood_system",
		component.WithDescription("Blood system tracking O2 and CO2 levels"),
		component.WithInputs(
			"time",
			"airflow",      // lung airflow: >0 inhaling (fresh air), <0 exhaling
			"alveolar_po2", // what the lungs are offering, mmHg (one signal per lung)
			"secretions",   // shared bus: any organ emits labeled substance signals here
			"glucose",      // current blood sugar from the reservoir, carried to organs
			"blood_loss",   // mL leaving the body through a wound
		),
		component.WithOutputs(
			"venous_blood", // composite: gases, content, hemoglobin, volume, glucose
			"spo2",         // plain floats, for observation/rendering
			"pao2",
			"paco2",
			"cao2",
		),
		component.WithActivationFunc(exchangeBloodGases),
		component.WithInitialState(func(state component.State) {
			state.Set(stateContent, bloodstream.NormalOxygenContent)
			state.Set(stateCarboxy, 0.0)
			state.Set(stateHemoglobin, bloodstream.NormalHemoglobin)
			state.Set(stateVolume, bloodstream.NormalBloodVolume)
			state.Set(stateAutotransfused, 0.0)
			state.Set(statePaCO2, bloodstream.NormalPaCO2)
			state.Set(stateGlucoseLevel, bloodstream.DefaultGlucoseLevel)
			state.Set(stateVentilation, 1.0)
			for _, hormone := range bloodstream.Hormones {
				state.Set(hormoneState(hormone), 0.0)
			}
			state.Set(stateDt, defaultDt)
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("da:blood_system: %w", err)
	}
	return c, nil
}

// exchangeBloodGases runs in two phases within a single inner-mesh run, because the
// breathing signal (lung airflow) only reaches this component a couple of cycles after
// the time tick does:
//
//   - Phase A (time present): publish the current O2/CO2 levels right away. Emitting
//     venous_blood early lets the lungs consume it together with their other inputs in
//     the same run, which keeps the feedback loop from deadlocking the mesh.
//   - Phase B (airflow present): fold this run's breathing and organ metabolism into the
//     stored levels, so the next tick publishes fresh values (a negligible ~10 ms lag).
//
// While only partial inputs have arrived (e.g. organ metabolism but not yet airflow) the
// component keeps them and waits, so nothing is dropped.
func exchangeBloodGases(_ context.Context, this *component.Component) error {
	// Latch the blood sugar the reservoir reports, whenever it arrives (on its
	// own mesh cycle), so the published venous blood always carries a value.
	if in := this.InputByName("glucose"); in.HasSignals() {
		this.State().Set(stateGlucoseLevel, in.Signals().First().Float64OrDefault(bloodstream.DefaultGlucoseLevel))
	}

	// Blood leaving through a wound takes its hemoglobin with it, which is the
	// part that matters: what is lost is not water but carrying capacity.
	if in := this.InputByName("blood_loss"); in.HasSignals() {
		var lost float64
		for sig := range in.Signals().All() {
			lost += sig.Float64OrDefault(0)
		}
		if err := bleed(this, lost); err != nil {
			return err
		}
	}

	// Phase A: time tick -> let time pass, publish current levels, remember dt.
	if this.InputByName("time").HasSignals() {
		dt, err := simtime.TickDurationInSec(this.InputByName("time").Signals().First())
		if err != nil {
			return err
		}
		this.State().Set(stateDt, dt)
		if err := advanceWithTime(this, dt); err != nil {
			return err
		}
		return publishBloodLevels(this)
	}

	// Phase B: fold in breathing (airflow) and organ metabolism (secretions) as
	// they arrive. This must not wait indefinitely for airflow: if both lungs have
	// failed it never comes, yet metabolism has to keep running -- O2 falls and CO2
	// rises, which is exactly what stopping the breathing should do.
	// updateBloodLevels treats absent airflow as zero net flow, so no fresh air is
	// pulled in.
	if this.InputByName("airflow").HasSignals() || this.InputByName("secretions").HasSignals() {
		if err := updateBloodLevels(this); err != nil {
			return err
		}
	}
	return nil
}

func publishBloodLevels(this *component.Component) error {
	content, err := this.State().GetTyped[float64](stateContent)
	if err != nil {
		return err
	}
	hemoglobin, err := this.State().GetTyped[float64](stateHemoglobin)
	if err != nil {
		return err
	}
	carboxy, err := this.State().GetTyped[float64](stateCarboxy)
	if err != nil {
		return err
	}
	paCO2, err := this.State().GetTyped[float64](statePaCO2)
	if err != nil {
		return err
	}

	effective := bloodstream.EffectiveHemoglobin(hemoglobin, carboxy)
	paO2 := bloodstream.TensionForContent(effective, content)

	// What a pulse oximeter would read, which is not the same as how much of the
	// blood is carrying oxygen.
	//
	// The instrument cannot tell oxyhemoglobin from carboxyhemoglobin and reports
	// the sum, so in carbon monoxide poisoning it reads *higher* than the truth
	// while the patient suffocates. Publishing the honest number here would be
	// modelling a better oximeter than exists and would quietly delete the most
	// dangerous fact about the poison. The number organs act on is the content,
	// which is on the same signal and is not fooled.
	oxyFraction := bloodstream.SaturationAt(paO2) / 100
	displayed := mathx.Clamp(
		(oxyFraction*(1-carboxy)+carboxy)*100,
		bloodstream.MinSaturation, bloodstream.MaxSaturation)

	volume, err := this.State().GetTyped[float64](stateVolume)
	if err != nil {
		return err
	}
	glucoseLevel, err := this.State().GetTyped[float64](stateGlucoseLevel)
	if err != nil {
		return err
	}
	venousBlood := signal.New("venous_blood").
		WithMeta("category", "gas").
		WithMeta("type", "venous").
		WithMeta("PaO2", paO2).
		WithMeta("PaCO2", paCO2).
		WithMeta("SpO2", displayed).
		WithMeta("COHb", carboxy*100).
		WithMeta("pH", bloodstream.PHAt(paCO2)).
		WithMeta("CaO2", content).
		WithMeta("hemoglobin", hemoglobin).
		WithMeta("volume_l", volume).
		WithMeta("glucose_level", glucoseLevel).
		WithMetaMany(circulatingHormones(this))

	return errors.Join(
		this.OutputByName("venous_blood").PutSignals(venousBlood),
		this.OutputByName("spo2").PutPayloads(displayed),
		this.OutputByName("pao2").PutPayloads(paO2),
		this.OutputByName("paco2").PutPayloads(paCO2),
		this.OutputByName("cao2").PutPayloads(content),
	)
}

func updateBloodLevels(this *component.Component) error {
	dt, err := this.State().GetTyped[float64](stateDt)
	if err != nil {
		return err
	}
	content, err := this.State().GetTyped[float64](stateContent)
	if err != nil {
		return err
	}
	hemoglobin, err := this.State().GetTyped[float64](stateHemoglobin)
	if err != nil {
		return err
	}
	carboxy, err := this.State().GetTyped[float64](stateCarboxy)
	if err != nil {
		return err
	}
	co2, err := this.State().GetTyped[float64](statePaCO2)
	if err != nil {
		return err
	}

	// Only the hemoglobin carbon monoxide has left alone can carry anything.
	effective := bloodstream.EffectiveHemoglobin(hemoglobin, carboxy)

	// Net airflow across both lungs.
	var netFlow float64
	for sig := range this.InputByName("airflow").Signals().All() {
		netFlow += sig.Float64OrDefault(0)
	}

	// On inhale, fresh air loads the blood toward what the lungs can offer:
	// saturation toward what alveolar tension (less the alveolar-arterial
	// gradient) supports, and carbon dioxide down toward what ventilation clears
	// it to. Both pulls are proportional to the remaining gap, so nothing
	// overshoots.
	//
	// How much of that happens depends on how much air is actually moving. This
	// is what makes breathing worth controlling: without it, gasping and quiet
	// breathing would exchange identically, a chemoreflex would have nothing to
	// achieve, and hypoventilation would not be dangerous.
	// How much air is moving, right now. It is deliberately not smoothed: carbon
	// dioxide leaves the body in bursts, one per breath, while the tissues make
	// it continuously. Averaging the airflow first would cancel the two against
	// each other and hold PaCO₂ almost perfectly flat -- which is not what an
	// arterial line shows, and which cost this model most of its respiratory
	// swing before the tests noticed.
	ventilation := mathx.Clamp(
		math.Abs(netFlow)/bloodstream.ReferenceVentilation, 0, bloodstream.MaxVentilationFactor)
	this.State().Set(stateVentilation, ventilation)

	// Oxygen is loaded on inhale, toward what the alveoli can offer. Moving more
	// air loads it faster, but only up to a point: blood leaving a normally
	// ventilated lung is already nearly saturated, which is why hyperventilating
	// blows off carbon dioxide without adding much oxygen.
	if netFlow > 0 {
		// Blood leaving the lung is in equilibrium with the alveoli, so the
		// content it carries away is whatever that tension supports on whatever
		// carrier is left. Both halves of that matter: the tension is what
		// altitude and a chamber move, and the carrier is what bleeding and
		// carbon monoxide take away.
		arterial := max(alveolarPO2(this)-bloodstream.AaGradient, bloodstream.MinPaO2)
		target := bloodstream.OxygenContentAt(effective, arterial)
		content += (target - content) * o2InhaleGain * ventilation * dt
	}

	// Carbon dioxide leaves in proportion to how much air is moving and how much
	// of it there is to carry away, so its arterial tension settles wherever
	// production divided by ventilation puts it.
	co2 -= bloodstream.CO2EliminationPerMmHg * ventilation * co2 * dt / bloodstream.CO2StoragePerMmHg

	// What the organs took out and put back. Draws are volumes per second, so
	// they have to be turned into a change in saturation, and that conversion is
	// where the blood's carrying capacity enters: the same demand costs far more
	// saturation when there is less hemoglobin, or less blood, to spread it over.
	//
	//	capacity (mL) = Hüfner × hemoglobin (g/dL) × volume (dL)
	//
	// A healthy adult holds about a litre of oxygen this way, and uses a quarter
	// of it a minute. Halve the hemoglobin and the same draw empties it twice as
	// fast -- which is why bleeding suffocates a body whose lungs are perfectly
	// good.
	var o2DrawPerSec, co2LoadPerSec, coLoad float64
	hormoneRates := map[string]float64{}
	for sig := range this.InputByName("secretions").Signals().All() {
		rate := sig.Float64OrDefault(0)
		switch sig.Meta().ValueOrDefault(bloodstream.SubstanceLabel, "") {
		case bloodstream.SubstanceO2Draw:
			o2DrawPerSec += rate
		case bloodstream.SubstanceCO2Load:
			co2LoadPerSec += rate
		case bloodstream.SubstanceCOLoad:
			// A dose, not a rate: a lungful of carbon monoxide binds what it
			// binds and does not un-bind on its own.
			coLoad += rate
		case bloodstream.SubstanceHormone:
			hormoneRates[sig.Meta().ValueOrDefault(bloodstream.HormoneLabel, "")] += rate
		}
	}

	accumulateHormones(this, hormoneRates, dt)

	// What the organs took: millilitres out of the millilitres carried, spread
	// through however many decilitres of blood there are. Lose volume and the
	// same draw costs more, which is why haemorrhage suffocates a body whose
	// lungs are perfectly good.
	volume, err := this.State().GetTyped[float64](stateVolume)
	if err != nil {
		return err
	}
	if dl := volume * bloodstream.DLPerLiter; dl > 0 {
		content -= o2DrawPerSec * dt / dl
	}

	// Carbon dioxide is still carried as a tension: it is far more soluble than
	// oxygen and its content is near enough linear in partial pressure over the
	// range a body survives, so the extra machinery would buy nothing.
	co2 += co2LoadPerSec * dt / bloodstream.CO2StoragePerMmHg

	// Carbon monoxide arrives here and leaves in advanceWithTime: binding is
	// something a breath does, and coming off again is something time does.
	if coLoad > 0 {
		this.State().Update(stateCarboxy, func(v any) any {
			return mathx.Clamp(v.(float64)+coLoad, 0, bloodstream.MaxCarboxyhemoglobin)
		})
	}

	// The ceiling is whatever the surviving carrier could hold at the highest
	// tension the body can be put at. It is a real ceiling and not a formality:
	// in a hyperbaric chamber the content genuinely does exceed what hemoglobin
	// alone can carry, because plasma is holding the difference.
	content = mathx.Clamp(content, 0, bloodstream.OxygenContentAt(effective, bloodstream.MaxPaO2))
	co2 = mathx.Clamp(co2, bloodstream.MinPaCO2, bloodstream.MaxPaCO2)

	this.State().Set(stateContent, content)
	this.State().Set(statePaCO2, co2)
	return nil
}

func hormoneState(hormone string) string {
	return string(stateHormonePrefix + hormone)
}

// advanceWithTime runs everything that happens because time passed rather than
// because a signal arrived: hormones clearing, carbon monoxide coming off the
// hemoglobin, fluid seeping back into an emptied circulation.
//
// It lives in the tick phase, and that placement is the whole point of it. This
// component is activated twice per tick -- once when the lungs report their
// airflow and once when the organs report what they consumed, because those
// arrive on different mesh cycles -- so anything time-based that ran in the
// integrating phase ran twice and aged the body at double speed. Hormone
// half-lives were half what they said, transcapillary refill was twice as
// quick, and carbon monoxide came off the carrier in fourteen minutes where the
// constant asked for twenty-eight.
//
// Signals may arrive any number of times per tick. A tick happens once. Work
// that depends on elapsed time belongs where the elapsed time is.
func advanceWithTime(this *component.Component, dt float64) error {
	// A hormone level is never a command that has to be cancelled: a gland that
	// stops secreting is a level that fades on its own, at whatever pace that
	// hormone is cleared. Adrenaline is gone in minutes, cortisol takes hours,
	// and that difference is the whole reason a body has both.
	for _, hormone := range bloodstream.Hormones {
		key := hormoneState(hormone)
		level, _ := this.State().GetTyped[float64](key)
		this.State().Set(key, mathx.Clamp(
			mathx.DecayToward(level, 0, dt, bloodstream.HormoneHalfLife(hormone)), 0, 1))
	}

	// Carbon monoxide comes off the hemoglobin at a pace set by how much oxygen
	// is competing for the same site, which is why the treatment for the poison
	// is the gas it displaced.
	content, err := this.State().GetTyped[float64](stateContent)
	if err != nil {
		return err
	}
	hemoglobin, err := this.State().GetTyped[float64](stateHemoglobin)
	if err != nil {
		return err
	}
	carboxy, err := this.State().GetTyped[float64](stateCarboxy)
	if err != nil {
		return err
	}
	effective := bloodstream.EffectiveHemoglobin(
		hemoglobin,
		carboxy)
	paO2 := bloodstream.TensionForContent(effective, content)

	this.State().Update(stateCarboxy, func(v any) any {
		return mathx.Clamp(
			mathx.DecayToward(v.(float64), 0, dt, bloodstream.COHalfLifeAt(paO2)),
			0, bloodstream.MaxCarboxyhemoglobin)
	})

	if err := refill(this, dt); err != nil {
		return err
	}
	return nil
}

// accumulateHormones folds this tick's secretion into each circulating level.
// The clearing half of the story is in advanceWithTime.
func accumulateHormones(this *component.Component, secreted map[string]float64, dt float64) {
	for _, hormone := range bloodstream.Hormones {
		key := hormoneState(hormone)
		level, _ := this.State().GetTyped[float64](key)
		this.State().Set(key, mathx.Clamp(level+secreted[hormone]*dt, 0, 1))
	}
}

// circulatingHormones is what the blood is currently carrying, ready to ride on
// the venous signal for any organ with the receptors to feel it.
func circulatingHormones(this *component.Component) map[string]float64 {
	levels := make(map[string]float64, len(bloodstream.Hormones))
	for _, hormone := range bloodstream.Hormones {
		levels[hormone], _ = this.State().GetTyped[float64](hormoneState(hormone))
	}
	return levels
}

// MinSurvivableVolume is the blood a circulation cannot go below and still be a
// circulation, in litres.
const MinSurvivableVolume = 1.5 // litres

// bleed takes whole blood out of the circulation.
//
// Whole blood, not water: what leaves a wound is blood, cells and all, so the
// concentration of what remains is unchanged. This is the reason a haemoglobin
// measured early in a haemorrhage is a trap -- it reads normal while the patient
// is exsanguinating, because the patient is losing red cells and plasma in the
// proportion they were already in.
func bleed(this *component.Component, lostMl float64) error {
	if lostMl <= 0 {
		return nil
	}

	volume, err := this.State().GetTyped[float64](stateVolume)
	if err != nil {
		return err
	}
	this.State().Set(stateVolume, max(volume-lostMl/1000.0, MinSurvivableVolume))
	return nil
}

// transcapillaryRefillHalfLifeSec is how fast the body pulls fluid in from its
// own tissues to replace a lost volume.
//
// It is slow -- this is an hours-long process, not a minutes-long one -- and its
// slowness is the whole clinical picture of the first hour after an injury: the
// pressure has to be defended by the heart and the vessels because the volume is
// not coming back yet. When it does come back it arrives as fluid without cells,
// which is why the haemoglobin falls *after* the bleeding has stopped.
// Ninety minutes, which is what "hours-long" above actually means. It was
// twenty, and twenty is fast enough to undo a haemorrhage while you watch: a
// body that had lost half its blood had most of the volume back inside a
// quarter of an hour and never decompensated at all.
const transcapillaryRefillHalfLifeSec = 90 * 60.0

// MaxAutotransfusionL is the most a body can lend itself, in litres.
//
// The interstitium is a reservoir, not a transfusion service: about a litre can
// be pulled across the capillary wall and no more. Without that cap the body
// refilled whatever it had lost, so a patient who had bled two and a half litres
// clawed the volume back from their own tissues, watched their oxygen delivery
// climb back over the injury threshold, and survived an exsanguination with
// nothing but a dead kidney to show for it. A litre is the difference between a
// bleed you compensate and one you need someone else's blood for.
const MaxAutotransfusionL = 1.0

// stateAutotransfused is how much has been borrowed so far.
const stateAutotransfused string = "autotransfused_l"

// refill moves interstitial fluid into the circulation, toward the volume the
// body wants. It buys back pressure at the cost of concentration.
func refill(this *component.Component, dt float64) error {
	volume, err := this.State().GetTyped[float64](stateVolume)
	if err != nil {
		return err
	}
	if volume >= bloodstream.NormalBloodVolume {
		return nil
	}

	borrowed, _ := this.State().GetTyped[float64](stateAutotransfused)
	if borrowed >= MaxAutotransfusionL {
		return nil
	}

	restored := mathx.DecayToward(volume, bloodstream.NormalBloodVolume, dt, transcapillaryRefillHalfLifeSec)
	if gain := restored - volume; borrowed+gain > MaxAutotransfusionL {
		restored = volume + (MaxAutotransfusionL - borrowed)
	}
	this.State().Set(stateAutotransfused, borrowed+(restored-volume))

	// The red cells are however many there were; they are now spread through a
	// larger volume, and so is the oxygen they are carrying. Diluting one without
	// the other would have the body gain oxygen by being given water.
	if restored > 0 {
		dilution := volume / restored
		this.State().Update(stateHemoglobin, func(v any) any { return v.(float64) * dilution })
		this.State().Update(stateContent, func(v any) any { return v.(float64) * dilution })
	}
	this.State().Set(stateVolume, restored)
	return nil
}

// alveolarPO2 is what the lungs are currently offering, averaged across them.
//
// Arterial blood is the mixture of what came back from every ventilated part of
// the lung, so an average is the right summary -- and it is why one destroyed
// lung halves neither the oxygen nor the body, but does drag the average down.
// Before a lung has said anything, the sea-level figure stands in.
func alveolarPO2(this *component.Component) float64 {
	in := this.InputByName("alveolar_po2")
	if in == nil || !in.HasSignals() {
		return bloodstream.SeaLevelAlveolarPO2
	}

	var sum float64
	var n int
	for sig := range in.Signals().All() {
		sum += sig.Float64OrDefault(bloodstream.SeaLevelAlveolarPO2)
		n++
	}
	if n == 0 {
		return bloodstream.SeaLevelAlveolarPO2
	}
	return sum / float64(n)
}
