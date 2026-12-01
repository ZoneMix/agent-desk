package doctor

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// Apply starts applying a ready fix. The work runs in a detached script
// because it rebuilds and restarts the engine itself.
func (d *Doctor) Apply(id string) error { return d.run(id, "apply", "ready") }

// Rollback undoes an applied fix.
func (d *Doctor) Rollback(id string) error { return d.run(id, "rollback", "applied") }

// Dismiss hides a fix without applying it.
func (d *Doctor) Dismiss(id string) error {
	dir, f, err := d.lookup(id)
	if err != nil {
		return err
	}
	f.Status = "dismissed"
	f.save(dir)
	return nil
}

func (d *Doctor) lookup(id string) (string, Fix, error) {
	if !validID.MatchString(id) {
		return "", Fix{}, errors.New("no such fix")
	}
	dir := d.fixDir(id)
	f, ok := loadFix(dir)
	if !ok {
		return "", Fix{}, errors.New("no such fix")
	}
	return dir, f, nil
}

func (d *Doctor) run(id, mode, want string) error {
	if !d.claimApplying() {
		return errors.New("another fix is already applying")
	}
	release := true
	defer func() {
		if release {
			d.setApplying(false)
		}
	}()
	dir, f, err := d.lookup(id)
	if err != nil {
		return err
	}
	if f.Status != want {
		return errors.New("this fix is " + f.Status + ", not " + want)
	}
	log, err := os.OpenFile(filepath.Join(dir, mode+".log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command("/bin/sh", filepath.Join(d.repo, "scripts", "doctor-apply.sh"), mode, dir, d.repo)
	cmd.Dir = d.repo
	cmd.Env = scrubbedEnv()
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // survives the engine stopping during the rebuild
	f.Status = map[string]string{"apply": "applying", "rollback": "rolling_back"}[mode]
	f.save(dir)
	if err := cmd.Start(); err != nil {
		f.Status = want
		f.save(dir)
		return err
	}
	release = false
	go func() {
		_ = cmd.Wait() // the script records its own result in fix.json
		d.setApplying(false)
	}()
	return nil
}

// claimApplying marks an apply/rollback active if none is already running.
func (d *Doctor) claimApplying() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.applying {
		return false
	}
	d.applying = true
	return true
}

// setApplying holds off investigations while a fix rebuilds the code.
func (d *Doctor) setApplying(on bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.applying = on
}
