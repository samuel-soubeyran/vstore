package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/ioutil"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/samuel-soubeyran/gojsonpointer"
	"gopkg.in/src-d/go-git.v4"
	"gopkg.in/src-d/go-git.v4/config"
	"gopkg.in/src-d/go-git.v4/plumbing"
	"gopkg.in/src-d/go-git.v4/plumbing/object"
	"gopkg.in/src-d/go-git.v4/plumbing/transport"
	"gopkg.in/src-d/go-git.v4/plumbing/transport/http"
	"gopkg.in/src-d/go-git.v4/plumbing/transport/ssh"
)

const (
	REPO_FOLDER_NAME  = "repo"
	STORE_FOLDER_NAME = "store"
	AUTHOR_NAME       = "vstore"
	AUTHOR_EMAIL      = "vstore@localhost"
	REMOTE_NAME       = "origin"
)

// ErrNotPushed means the change is committed locally but the push failed.
var ErrNotPushed = errors.New("change committed locally but not pushed; it will be pushed on the next run")

func GetStorePath() (string, error) {
	path, err := GetRootPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(path, REPO_FOLDER_NAME, STORE_FOLDER_NAME), nil
}

func GetRepoPath() (string, error) {
	path, err := GetRootPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(path, REPO_FOLDER_NAME), nil
}

// GitAuth builds credentials from the environment.
//   - HTTPS: VSTORE_GIT_TOKEN (and optional VSTORE_GIT_USER)
//   - SSH: VSTORE_SSH_KEY (and optional VSTORE_SSH_KEY_PASSPHRASE); otherwise the SSH agent
func GitAuth(remote string) (transport.AuthMethod, error) {
	if strings.HasPrefix(remote, "http://") || strings.HasPrefix(remote, "https://") {
		token := os.Getenv("VSTORE_GIT_TOKEN")
		if token == "" {
			return nil, nil
		}
		user := os.Getenv("VSTORE_GIT_USER")
		if user == "" {
			user = "x-token-auth"
		}
		return &http.BasicAuth{Username: user, Password: token}, nil
	}
	if keyPath := os.Getenv("VSTORE_SSH_KEY"); keyPath != "" {
		ep, err := transport.NewEndpoint(remote)
		if err != nil {
			return nil, err
		}
		user := ep.User
		if user == "" {
			user = "git"
		}
		auth, err := ssh.NewPublicKeysFromFile(user, keyPath, os.Getenv("VSTORE_SSH_KEY_PASSPHRASE"))
		if err != nil {
			return nil, fmt.Errorf("couldn't load SSH key %v: %w", keyPath, err)
		}
		return auth, nil
	}
	return nil, nil
}

// SyncStore clones the store on first use, then pulls. Local commits that
// never reached the remote are pushed. It fails when local and remote diverged.
func SyncStore(remote string) error {
	repoPath, err := GetRepoPath()
	if err != nil {
		return err
	}
	exists, err := PathExists(repoPath)
	if err != nil {
		return err
	}
	if !exists {
		return CreateStore(remote)
	}
	auth, err := GitAuth(remote)
	if err != nil {
		return err
	}
	repo, err := git.PlainOpen(repoPath)
	if err != nil {
		return fmt.Errorf("couldn't open repository at %v (run `vstore reset` to start over): %w", repoPath, err)
	}
	head, err := repo.Head()
	if err == plumbing.ErrReferenceNotFound {
		// No commit yet: initialised from an empty remote.
		return nil
	}
	if err != nil {
		return err
	}
	worktree, err := repo.Worktree()
	if err != nil {
		return err
	}
	if err = makeObjectsWritable(repoPath); err != nil {
		return fmt.Errorf("couldn't prepare git objects: %w", err)
	}
	err = worktree.Pull(&git.PullOptions{RemoteName: REMOTE_NAME, ReferenceName: head.Name(), Auth: auth})
	switch err {
	case nil, git.NoErrAlreadyUpToDate:
		return nil
	case transport.ErrEmptyRemoteRepository:
		// Our commits never reached the remote.
		return push(repo, auth)
	case git.ErrNonFastForwardUpdate:
		ahead, aerr := localIsAhead(repo, head)
		if aerr != nil {
			return aerr
		}
		if !ahead {
			return fmt.Errorf("local store at %v and remote have diverged; resolve with git in that folder", repoPath)
		}
		return push(repo, auth)
	default:
		return fmt.Errorf("couldn't pull from remote: %w", err)
	}
}

// localIsAhead reports whether the remote branch is an ancestor of local HEAD.
func localIsAhead(repo *git.Repository, head *plumbing.Reference) (bool, error) {
	remoteRef, err := repo.Reference(plumbing.NewRemoteReferenceName(REMOTE_NAME, head.Name().Short()), true)
	if err != nil {
		return false, err
	}
	local, err := repo.CommitObject(head.Hash())
	if err != nil {
		return false, err
	}
	remoteCommit, err := repo.CommitObject(remoteRef.Hash())
	if err != nil {
		return false, err
	}
	return remoteCommit.IsAncestor(local)
}

func push(repo *git.Repository, auth transport.AuthMethod) error {
	err := repo.Push(&git.PushOptions{RemoteName: REMOTE_NAME, Auth: auth})
	if err != nil && err != git.NoErrAlreadyUpToDate {
		return fmt.Errorf("couldn't push to remote: %w", err)
	}
	return nil
}

// CreateStore clones the remote. An empty remote gets a fresh repository.
// On failure nothing is left behind, so the next run retries the clone.
func CreateStore(remote string) (err error) {
	repoPath, err := GetRepoPath()
	if err != nil {
		return err
	}
	if _, err = CreateRootDir(); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(repoPath)
		}
	}()
	auth, err := GitAuth(remote)
	if err != nil {
		return err
	}
	_, err = git.PlainClone(repoPath, false, &git.CloneOptions{URL: remote, Auth: auth})
	if err == transport.ErrEmptyRemoteRepository {
		os.RemoveAll(repoPath)
		var repo *git.Repository
		repo, err = git.PlainInit(repoPath, false)
		if err != nil {
			return fmt.Errorf("couldn't init repository: %w", err)
		}
		_, err = repo.CreateRemote(&config.RemoteConfig{Name: REMOTE_NAME, URLs: []string{remote}})
		if err != nil {
			return fmt.Errorf("couldn't add remote: %w", err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("couldn't clone %v: %w", remote, err)
	}
	return nil
}

func GetRawJsonContent(path string, masterPassword string) ([]byte, error) {
	b, err := ioutil.ReadFile(path)
	if err != nil {
		return nil, err
	}
	plaintext, _, err := DecryptWithPassword(b, masterPassword)
	if err != nil {
		return nil, fmt.Errorf("%v: %w", path, err)
	}
	return plaintext, nil
}

func GetJsonContent(path string, masterPassword string) (map[string]interface{}, error) {
	jsonDocument := map[string]interface{}{}
	rawjson, err := GetRawJsonContent(path, masterPassword)
	if err != nil {
		if os.IsNotExist(err) {
			return jsonDocument, nil
		}
		return nil, err
	}
	if err = json.Unmarshal(rawjson, &jsonDocument); err != nil {
		return nil, fmt.Errorf("couldn't read content of %v as JSON object: %w", path, err)
	}
	return jsonDocument, nil
}

// makeObjectsWritable clears the read-only flag on git objects and deletes
// leftover temp files. git CLI writes objects read-only; go-git v4 rewrites
// objects that already exist, and on Windows a rename onto a read-only file
// fails with "Access is denied".
func makeObjectsWritable(repoPath string) error {
	objects := filepath.Join(repoPath, ".git", "objects")
	return filepath.Walk(objects, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		if strings.HasPrefix(info.Name(), "tmp_obj_") {
			return os.Remove(path)
		}
		if info.Mode().Perm()&0200 == 0 {
			return os.Chmod(path, info.Mode().Perm()|0200)
		}
		return nil
	})
}

// StoreUpdateRemote stages path (added, changed or deleted), commits and pushes.
func StoreUpdateRemote(path string, remote string) error {
	repoPath, err := GetRepoPath()
	if err != nil {
		return err
	}
	if err = makeObjectsWritable(repoPath); err != nil {
		return fmt.Errorf("couldn't prepare git objects: %w", err)
	}
	repo, err := git.PlainOpen(repoPath)
	if err != nil {
		return fmt.Errorf("couldn't open repo at %v: %w", repoPath, err)
	}
	worktree, err := repo.Worktree()
	if err != nil {
		return err
	}
	relpath, err := filepath.Rel(repoPath, path)
	if err != nil {
		return err
	}
	if _, err = worktree.Add(relpath); err != nil {
		return fmt.Errorf("couldn't add %v to index: %w", relpath, err)
	}
	signature := object.Signature{Name: AUTHOR_NAME, Email: AUTHOR_EMAIL, When: time.Now()}
	_, err = worktree.Commit(fmt.Sprintf("Update content at %s", filepath.ToSlash(relpath)), &git.CommitOptions{
		Author: &signature,
	})
	if err != nil {
		return fmt.Errorf("couldn't commit: %w", err)
	}
	auth, err := GitAuth(remote)
	if err != nil {
		return err
	}
	if err = push(repo, auth); err != nil {
		HandleErr(err, "push failed")
		return ErrNotPushed
	}
	return nil
}

// StoreWriteDocument encrypts the document, writes it to path and syncs the remote.
func StoreWriteDocument(path string, jsonDocument map[string]interface{}, masterPassword string, remote string) error {
	nb, err := json.Marshal(jsonDocument)
	if err != nil {
		return err
	}
	encrypted, err := EncryptWithPassword(nb, masterPassword)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	if err = ioutil.WriteFile(path, encrypted, 0600); err != nil {
		return fmt.Errorf("couldn't write %v: %w", path, err)
	}
	return StoreUpdateRemote(path, remote)
}

func StoreSetValue(path string, property string, value string, masterPassword string, remote string) error {
	jsonDocument, err := GetJsonContent(path, masterPassword)
	if err != nil {
		return err
	}
	pointer, err := gojsonpointer.NewJsonPointer(property)
	if err != nil {
		return fmt.Errorf("%v is not a valid JSON pointer: %w", property, err)
	}
	if pointer.String() == "" {
		return errors.New("JSON pointer must name a key, e.g. /password")
	}
	if _, err = pointer.Set(jsonDocument, value); err != nil {
		return fmt.Errorf("couldn't set %v in %v: %w", property, path, err)
	}
	return StoreWriteDocument(path, jsonDocument, masterPassword, remote)
}

// StoreGetValue returns the value at property. Strings come back raw, anything else as JSON.
func StoreGetValue(path string, property string, masterPassword string) (string, error) {
	if _, err := os.Stat(path); err != nil {
		return "", err
	}
	jsonDocument, err := GetJsonContent(path, masterPassword)
	if err != nil {
		return "", err
	}
	pointer, err := gojsonpointer.NewJsonPointer(property)
	if err != nil {
		return "", fmt.Errorf("%v is not a valid JSON pointer: %w", property, err)
	}
	value, _, err := pointer.Get(jsonDocument)
	if err != nil {
		return "", fmt.Errorf("no value at %v: %w", property, err)
	}
	if s, ok := value.(string); ok {
		return s, nil
	}
	b, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
