package mesh

import (
	"context"
	"errors"
	"net/http"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	"github.com/vetchium/src/typespec/problem"
	federationproblem "github.com/vetchium/src/typespec/problem/federation"
	coordinatorproblem "github.com/vetchium/src/typespec/problem/global-coordinator"

	"backend/internal/apiserver"
	"backend/internal/federation/commands"
	"backend/internal/meshapi"
	"backend/internal/meshidentity"
)

// commandAnswer is what one attempt at a command gave: a stored outcome, or
// the problem that the relay answers with.
type commandAnswer struct {
	response commands.Response
	problem  *problem.Details
}

// RelayExecuteCommand routes a command from this tenant's API servers and
// workers to the tenant that holds its authority principal's number. The
// tenant comes from the copy of the table at each attempt.
//
//vetchium:multiple-commits a misdirected attempt records nothing, and the repeat is one command with one ledger entry
func RelayExecuteCommand(s *meshapi.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !authenticateRelay(s.Runtime, w, r, s.Credential) {
			return
		}
		var request federationspec.RelayCommandRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		answer, ok := attemptCommand(s, w, r, request)
		if ok && answer.problem != nil && answer.problem.Type ==
			federationproblem.AuthorityMisdirectedError.Type {
			// The copy of the table was behind: load it and repeat once.
			if err := s.Shards.Refresh(r.Context()); err != nil {
				s.WarnContext(r.Context(), "country_shards not refreshed",
					"event", "federation_command_unrouted",
					"kind", request.Kind, "error", err)
			} else {
				answer, ok = attemptCommand(s, w, r, request)
			}
		}
		if !ok {
			return
		}
		if answer.problem != nil {
			s.Problem(r.Context(), w, *answer.problem)
			return
		}
		writeCommandResult(s, w, r, answer.response)
	}
}

// attemptCommand resolves the authority and runs the command there. It
// returns false after it answered the request itself.
func attemptCommand(
	s *meshapi.Server, w http.ResponseWriter, r *http.Request,
	request federationspec.RelayCommandRequest,
) (commandAnswer, bool) {
	resolved, details, err := s.Directory.ResolvePrincipal(r.Context(),
		directoryspec.ResolvePrincipalRequest{
			PrincipalType: request.AuthorityPrincipalType,
			PrincipalDID:  request.AuthorityPrincipalDID,
		})
	if err != nil || (details != nil && details.Type !=
		coordinatorproblem.DirectoryEntryNotFoundError.Type) {
		s.WarnContext(r.Context(), "federation command authority unresolved",
			"event", "federation_command_unrouted",
			"kind", request.Kind, "error", err)
		s.Problem(r.Context(), w, federationproblem.AuthorityUnavailableError)
		return commandAnswer{}, false
	}
	if details != nil {
		s.Problem(r.Context(), w, federationproblem.AuthorityNotFoundError)
		return commandAnswer{}, false
	}
	addressed := federationspec.ExecuteCommandRequest{
		RelayCommandRequest:       request,
		DestinationCountryShardID: resolved.CountryShardID,
	}
	if string(resolved.HomeTenantID) == s.TenantID {
		return executeHere(s, w, r, addressed, s.TenantID)
	}
	return executeAtPeer(r.Context(), s, w, addressed, resolved.HomeTenantID)
}

func executeAtPeer(
	ctx context.Context, s *meshapi.Server, w http.ResponseWriter,
	request federationspec.ExecuteCommandRequest,
	tenant directoryspec.TenantID,
) (commandAnswer, bool) {
	outcome, err := s.CommandPeers.Execute(ctx, tenant, request)
	if errors.Is(err, commands.ErrNotSent) {
		s.WarnContext(ctx, "federation command peer unreachable",
			"event", "federation_command_not_sent",
			"kind", request.Kind, "tenant", tenant, "error", err)
		s.Problem(ctx, w, federationproblem.AuthorityUnavailableError)
		return commandAnswer{}, false
	}
	if err != nil {
		s.WarnContext(ctx, "federation command peer outcome unknown",
			"event", "federation_command_outcome_unknown",
			"kind", request.Kind, "tenant", tenant, "error", err)
		s.Problem(ctx, w, federationproblem.CommandOutcomeUnknownError)
		return commandAnswer{}, false
	}
	if outcome.Problem != nil {
		passed := peerCommandProblem(*outcome.Problem)
		return commandAnswer{problem: &passed}, true
	}
	return commandAnswer{response: *outcome.Result}, true
}

// PeerExecuteCommand executes a command another tenant sent to this
// authority, attributing it to the tenant its client certificate names.
func PeerExecuteCommand(s *meshapi.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		caller, ok := meshidentity.TenantFromContext(r.Context())
		if !ok {
			s.AuthenticationProblem(r.Context(), w,
				coordinatorproblem.MeshPeerAuthenticationRequiredError,
				`MutualTLS realm="mesh-api"`)
			return
		}
		var request federationspec.ExecuteCommandRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		answer, ok := executeHere(s, w, r, request, string(caller))
		switch {
		case !ok:
		case answer.problem != nil:
			s.Problem(r.Context(), w, *answer.problem)
		default:
			writeCommandResult(s, w, r, answer.response)
		}
	}
}

// executeHere runs the command in this tenant. It returns false after it
// answered the request with a failure that no other attempt changes.
func executeHere(
	s *meshapi.Server, w http.ResponseWriter, r *http.Request,
	request federationspec.ExecuteCommandRequest, sourceTenantID string,
) (commandAnswer, bool) {
	command, err := commands.FromWire(request, sourceTenantID)
	if err != nil {
		s.InternalError(r.Context(), w, "parse validated federation command", err)
		return commandAnswer{}, false
	}
	response, err := s.Commands.Execute(r.Context(), command)
	switch {
	case errors.Is(err, commands.ErrCommandConflict):
		s.Problem(r.Context(), w, federationproblem.CommandConflictError)
	case errors.Is(err, commands.ErrMisdirected):
		return commandAnswer{
			problem: &federationproblem.AuthorityMisdirectedError,
		}, true
	case errors.Is(err, commands.ErrUnsupportedKind):
		s.ValidationFailed(r.Context(), w, []string{"kind"})
	case err != nil:
		s.InternalError(r.Context(), w, "execute federation command", err)
	default:
		return commandAnswer{response: response}, true
	}
	return commandAnswer{}, false
}

func writeCommandResult(
	s *meshapi.Server, w http.ResponseWriter, r *http.Request,
	response commands.Response,
) {
	w.Header().Set("Cache-Control", "no-store")
	s.JSON(r.Context(), w, http.StatusOK, commands.WireResult(response))
}

// peerCommandProblem passes on only the problems the relay contract
// declares; anything else from a peer leaves the outcome unknown.
func peerCommandProblem(details problem.Details) problem.Details {
	for _, known := range []problem.Details{
		federationproblem.CommandConflictError,
		federationproblem.AuthorityMisdirectedError,
		problem.InvalidJSONError,
	} {
		if details.Type == known.Type {
			return known
		}
	}
	if details.Type == problem.ValidationFailedError.Type {
		passed := problem.ValidationFailedError
		passed.Fields = details.Fields
		return passed
	}
	return federationproblem.CommandOutcomeUnknownError
}
